// wiki-folder-quality audits and conservatively soft-deletes proven automatic
// leaf folders. Connection authority is supplied by the operator through PGURL.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/jackc/pgx/v5"
)

type folderSnapshot struct {
	ID              string `json:"id"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
}

type folderPlan struct {
	Version   int               `json:"version"`
	Database  string            `json:"database"`
	CreatedAt time.Time         `json:"created_at"`
	DeletedAt *time.Time        `json:"deleted_at,omitempty"`
	Folders   []json.RawMessage `json:"folders"`
}

// Keep archived pages, every child (including empty manual children), unknown
// provenance, human retention, and KB work/checkpoints. Known terminal receipts
// do not represent active work; unknown or claimed records still block cleanup.
// A stale empty count
// is never used as authority. Sources, pages and revisions are never mutated.
const eligibleFolder = `f.deleted_at IS NULL AND f.origin='ai' AND NOT f.retain_empty
 AND EXISTS(SELECT 1 FROM knowledge_bases kb JOIN tenants t ON t.id=kb.tenant_id
   WHERE kb.id=f.knowledge_base_id AND kb.tenant_id=f.tenant_id AND kb.deleted_at IS NULL
   AND t.deleted_at IS NULL AND t.status='active')
 AND NOT EXISTS(SELECT 1 FROM wiki_pages p WHERE p.folder_id=f.id AND p.deleted_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM wiki_folders c WHERE c.parent_id=f.id AND c.deleted_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM task_pending_ops o WHERE
   (o.scope_id=f.knowledge_base_id AND NOT COALESCE(o.claimed_at IS NULL AND (
     (o.scope='wiki_processing_state' AND o.task_type='wiki:state' AND o.op='resolved')
     OR (o.scope='wiki_document_skip' AND o.task_type='wiki:document_skip'
       AND o.op IN ('resolved','no_wiki','skipped'))
     OR (o.scope='wiki_regeneration_archive' AND o.task_type='wiki:ingest' AND o.op='retract')
     OR (o.scope='wiki_page_recovery_audit' AND o.task_type='wiki:page_recovery' AND o.op='applied')
     OR (o.scope='wiki_source_map_checkpoint' AND o.task_type='wiki:map_checkpoint' AND o.op='cached')
     OR (o.scope='wiki_source_recovery_audit' AND o.task_type='wiki:source_recovery' AND o.op='observed')
     OR (o.scope='wiki_source_recovery_plan' AND o.task_type='wiki:source_recovery' AND o.op='ingest_applied')
   ),false)) OR o.payload::text LIKE '%'||f.id||'%')
 AND NOT EXISTS(SELECT 1 FROM wiki_generation_checkpoints c WHERE c.knowledge_base_id=f.knowledge_base_id
   AND COALESCE(c.state,'')<>'persisted')`

func writePrivate(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // write and fsync errors are returned below
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		directory, e := os.Open(filepath.Dir(path))
		if e != nil {
			return e
		}
		defer directory.Close() //nolint:errcheck // only the sync result matters
		return directory.Sync()
	}
	return nil
}

func readPlan(path string) (*folderPlan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) > 16<<20 {
		return nil, errors.New("folder plan too large")
	}
	var plan folderPlan
	if err = json.Unmarshal(data, &plan); err != nil {
		return nil, err
	}
	if plan.Version != 1 || len(plan.Folders) > 10000 || plan.Database == "" {
		return nil, errors.New("invalid folder plan")
	}
	seen := map[string]bool{}
	for _, raw := range plan.Folders {
		var row folderSnapshot
		if err = json.Unmarshal(raw, &row); err != nil {
			return nil, err
		}
		if row.ID == "" || row.KnowledgeBaseID == "" || seen[row.ID] {
			return nil, errors.New("invalid folder identity")
		}
		seen[row.ID] = true
	}
	return &plan, nil
}

func audit(ctx context.Context, conn *pgx.Conn) (*folderPlan, error) {
	var db string
	if err := conn.QueryRow(ctx, "SELECT current_database()").Scan(&db); err != nil {
		return nil, err
	}
	rows, err := conn.Query(
		ctx,
		"SELECT to_jsonb(f) FROM wiki_folders f WHERE "+eligibleFolder+" ORDER BY f.id LIMIT 10001",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	plan := &folderPlan{Version: 1, Database: db, CreatedAt: time.Now().UTC(), Folders: []json.RawMessage{}}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		plan.Folders = append(plan.Folders, json.RawMessage(raw))
	}
	if len(plan.Folders) > 10000 {
		return nil, errors.New("candidate cap exceeded; audit a smaller database scope")
	}
	return plan, rows.Err()
}

func apply(ctx context.Context, conn *pgx.Conn, plan *folderPlan, backup string, restore bool) (int, error) {
	var db string
	if err := conn.QueryRow(ctx, "SELECT current_database()").Scan(&db); err != nil {
		return 0, err
	}
	if plan.Database != db || restore && plan.DeletedAt == nil {
		return 0, errors.New("plan database or recovery marker mismatch")
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(context.Background()) //nolint:errcheck // no-op after commit
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='10s'"); err != nil {
		return 0, err
	}
	stamp := time.Now().UTC().Truncate(time.Microsecond)
	before := folderPlan{
		Version:   1,
		Database:  db,
		CreatedAt: time.Now().UTC(),
		DeletedAt: &stamp,
		Folders:   []json.RawMessage{},
	}
	// Lock parents before children, using the same live folder row lock as
	// normal generation. Plans are sorted by audit; reject foreign snapshots.
	for _, raw := range plan.Folders {
		var row folderSnapshot
		if err = json.Unmarshal(raw, &row); err != nil {
			return 0, err
		}
		var actual []byte
		err = tx.QueryRow(ctx, "SELECT to_jsonb(f) FROM wiki_folders f WHERE id=$1 FOR UPDATE", row.ID).Scan(&actual)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		var canonical bytes.Buffer
		if err = json.Compact(&canonical, raw); err != nil {
			return 0, err
		}
		// JSONB equality below ignores textual whitespace/key ordering. Snapshot
		// changes, concurrent edits and already-applied rows all become no-ops.
		var matches bool
		if !restore {
			err = tx.QueryRow(ctx, "SELECT to_jsonb(f)=$2::jsonb AND ("+
				eligibleFolder+") FROM wiki_folders f WHERE id=$1",
				row.ID, canonical.String()).
				Scan(&matches)
		} else {
			err = tx.QueryRow(ctx, `SELECT COALESCE(f.deleted_at=$3,false) AND
 (to_jsonb(f)-'deleted_at')=($2::jsonb-'deleted_at') AND
 (f.parent_id='' OR EXISTS(SELECT 1 FROM wiki_folders p WHERE p.id=f.parent_id
 AND p.knowledge_base_id=f.knowledge_base_id AND p.tenant_id=f.tenant_id AND p.deleted_at IS NULL))
 FROM wiki_folders f WHERE f.id=$1`, row.ID, canonical.String(), plan.DeletedAt).Scan(&matches)
		}
		if err != nil {
			return 0, err
		}
		if matches {
			before.Folders = append(before.Folders, json.RawMessage(actual))
		}
	}
	if len(before.Folders) == 0 {
		return 0, nil
	}
	// The backup is durable before any mutation. A disconnect or failed write
	// leaves the transaction rolled back; an ambiguous commit can be retried
	// with the same plan and a new backup path without deleting additional rows.
	if err = writePrivate(backup, before); err != nil {
		return 0, err
	}
	changed := 0
	for _, raw := range before.Folders {
		var row folderSnapshot
		if err = json.Unmarshal(raw, &row); err != nil {
			return 0, err
		}
		var value any = stamp
		if restore {
			value = nil
		}
		condition := "true"
		if !restore {
			condition = eligibleFolder
		}
		result, e := tx.Exec(
			ctx,
			"UPDATE wiki_folders f SET deleted_at=$2 WHERE id=$1 AND ("+condition+")",
			row.ID,
			value,
		)
		if e != nil {
			return 0, e
		}
		changed += int(result.RowsAffected())
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return changed, nil
}

func run() error {
	mode := flag.String("mode", "audit", "audit, apply, or restore")
	input := flag.String("plan", "", "audit plan (apply) or backup (restore)")
	output := flag.String("output", "", "new audit or pre-mutation backup file")
	flag.Parse()
	if *output == "" || (*mode != "audit" && *mode != "apply" && *mode != "restore") {
		return errors.New("invalid mode or missing output")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dsn := os.Getenv("PGURL")
	if dsn == "" {
		return errors.New("PGURL is required")
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("database connection failed")
	}
	defer conn.Close(context.Background()) //nolint:errcheck // process owns this connection
	count := 0
	if *mode == "audit" {
		plan, e := audit(ctx, conn)
		if e != nil {
			return e
		}
		count = len(plan.Folders)
		if err = writePrivate(*output, plan); err != nil {
			return err
		}
	} else {
		plan, e := readPlan(*input)
		if e != nil {
			return e
		}
		count, err = apply(ctx, conn, plan, *output, *mode == "restore")
		if err != nil {
			return err
		}
	}
	receipt := map[string]any{"mode": *mode, "folders": count, "backup_written": false}
	if count > 0 || *mode == "audit" {
		data, readErr := os.ReadFile(*output)
		if readErr != nil {
			return readErr
		}
		receipt["output_sha256"] = fmt.Sprintf("%x", sha256.Sum256(data))
		receipt["backup_written"] = *mode != "audit"
	}
	return json.NewEncoder(os.Stdout).Encode(receipt)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "wiki folder operation failed:", err)
		os.Exit(1)
	}
}
