// Package migration applies extension migrations independently of WeKnora's
// native migration version, without allowing a changed migration to pass.
package migration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"gorm.io/gorm"
)

var migrationFiles = []string{
	"000001_document_acl.up.sql",
	"000002_document_creator.up.sql",
	"000003_external_binding.up.sql",
	"000004_retrieval_candidates.up.sql",
}

// A dedicated transaction-scoped PostgreSQL advisory lock serializes both
// initial table creation and migrations across application instances.
const advisoryLock int64 = 0x574b41434c000001

type migrationRow struct {
	Version  int
	Checksum string
}
type migrationInput struct {
	version                  int
	filename, body, checksum string
}

func loadInputs(files fs.FS) ([]migrationInput, error) {
	if files == nil {
		return nil, errors.New("ACL migration requires files")
	}
	inputs := make([]migrationInput, 0, len(migrationFiles))
	for i, filename := range migrationFiles {
		content, err := fs.ReadFile(files, filename)
		if err != nil {
			return nil, fmt.Errorf("read ACL migration %s: %w", filename, err)
		}
		text := strings.TrimSpace(string(content))
		if !strings.HasPrefix(text, "BEGIN;\n") || !strings.HasSuffix(text, "\nCOMMIT;") {
			return nil, fmt.Errorf("invalid ACL migration transaction wrapper: %s", filename)
		}
		body := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "BEGIN;\n"), "\nCOMMIT;"))
		if body == "" {
			return nil, fmt.Errorf("empty ACL migration: %s", filename)
		}
		digest := sha256.Sum256(content)
		inputs = append(
			inputs,
			migrationInput{version: i + 1, filename: filename, body: body, checksum: hex.EncodeToString(digest[:])},
		)
	}
	return inputs, nil
}

func checkedRows(db *gorm.DB, inputs []migrationInput) (int, error) {
	var applied []migrationRow
	if err := db.Table("acl_schema_migrations").Order("version").Find(&applied).Error; err != nil {
		return 0, fmt.Errorf("read ACL migration tracking: %w", err)
	}
	if len(applied) > len(inputs) {
		return 0, errors.New("database has unknown ACL migration versions")
	}
	for i, row := range applied {
		if row.Version != inputs[i].version {
			return 0, errors.New("database has unknown or missing ACL migration versions")
		}
		if row.Checksum != inputs[i].checksum {
			return 0, fmt.Errorf("ACL migration checksum mismatch: version %d", row.Version)
		}
	}
	return len(applied), nil
}

// checkSchema detects lost protection primitives even if the migration ledger
// remains intact. It uses only catalog reads and can run with auto-migrate off.
func checkSchema(db *gorm.DB) error {
	const query = `SELECT
		EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema()
			AND table_name='knowledges' AND column_name='acl_protected' AND data_type='boolean'
			AND is_nullable='NO' AND column_default IN ('false','false::boolean'))
		AND EXISTS (SELECT 1 FROM pg_trigger t WHERE t.tgrelid=to_regclass(format('%I.acl_document_policies',` +
		`current_schema()))
			AND t.tgname='trg_acl_mark_document_protected' AND NOT t.tgisinternal AND t.tgenabled IN ('O','A'))
		AND NOT EXISTS (
			SELECT 1 FROM (VALUES
				('acl_document_policies','pk_acl_document_policies','p'),
				('acl_document_policies','ck_acl_policy_tenant','c'),
				('acl_document_policies','ck_acl_policy_mode','c'),
				('acl_document_policies','ck_acl_policy_status','c'),
				('acl_document_policies','ck_acl_policy_version','c'),
				('acl_document_policies','fk_acl_policy_knowledge','f'),
				('acl_document_grants','pk_acl_document_grants','p'),
				('acl_document_grants','ck_acl_grant_tenant','c'),
				('acl_document_grants','ck_acl_grant_type','c'),
				('acl_document_grants','ck_acl_grant_subject','c'),
				('acl_document_grants','ck_acl_grant_external_namespace','c'),
				('acl_document_grants','uq_acl_document_grant','u'),
				('acl_document_grants','fk_acl_grant_policy','f'),
				('acl_external_identities','pk_acl_external_identities','p'),
				('acl_external_identities','ck_acl_identity_tenant','c'),
				('acl_external_identities','ck_acl_identity_namespace','c'),
				('acl_external_identities','ck_acl_identity_type','c'),
				('acl_external_identities','ck_acl_identity_subject','c'),
				('acl_external_identities','ck_acl_identity_status','c'),
				('acl_external_identities','uq_acl_external_identity','u'),
				('acl_external_identities','fk_acl_identity_user','f'),
				('acl_document_creators','pk_acl_document_creators','p'),
				('acl_document_creators','ck_acl_creator_tenant','c'),
				('acl_document_creators','fk_acl_creator_knowledge','f'),
				('acl_document_creators','fk_acl_creator_user','f'),
				('acl_external_bindings','pk_acl_external_bindings','p'),
				('acl_external_bindings','uq_acl_external_binding','u'),
				('acl_external_bindings','fk_acl_binding_knowledge','f'),
				('acl_external_bindings','ck_acl_binding_tenant','c'),
				('acl_external_bindings','ck_acl_binding_source','c'),
				('acl_external_bindings','ck_acl_binding_document','c'),
				('acl_external_bindings','ck_acl_binding_namespace','c')
			) AS required(table_name, constraint_name, constraint_type)
			WHERE NOT EXISTS (SELECT 1 FROM pg_constraint c
				WHERE c.conrelid=to_regclass(format('%I.%I',current_schema(),required.table_name))
				AND c.conname=required.constraint_name AND c.contype=required.constraint_type::"char" ` +
		`AND c.convalidated)
		) AS valid`
	var valid bool
	if err := db.Raw(query).Scan(&valid).Error; err != nil {
		return fmt.Errorf("verify ACL schema: %w", err)
	}
	if !valid {
		return errors.New("ACL schema is missing required protection primitives")
	}
	return nil
}

// Verify checks migration state without changing the database, for deployments
// that manage migrations separately and disable automatic migration.
func Verify(ctx context.Context, db *gorm.DB, files fs.FS) error {
	if db == nil {
		return errors.New("ACL migration requires database")
	}
	inputs, err := loadInputs(files)
	if err != nil {
		return err
	}
	count, err := checkedRows(db.WithContext(ctx), inputs)
	if err != nil {
		return err
	}
	if count != len(inputs) {
		return errors.New("ACL database migrations are pending")
	}
	return checkSchema(db.WithContext(ctx))
}

// Apply validates every known checksum and applies pending migrations in one
// transaction. Unknown or missing recorded versions fail rather than downgrade.
func Apply(ctx context.Context, db *gorm.DB, files fs.FS) error {
	if db == nil {
		return errors.New("ACL migration requires database")
	}
	inputs, err := loadInputs(files)
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", advisoryLock).Error; err != nil {
			return fmt.Errorf("lock ACL migration: %w", err)
		}
		if err := tx.Exec(
			"CREATE TABLE IF NOT EXISTS acl_schema_migrations (version integer " +
				"PRIMARY KEY, checksum char(64) NOT NULL, applied_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP)",
		).Error; err != nil {
			return fmt.Errorf("create ACL migration tracking: %w", err)
		}
		count, err := checkedRows(tx, inputs)
		if err != nil {
			return err
		}
		for _, input := range inputs[count:] {
			if err := tx.Exec(input.body).Error; err != nil {
				return fmt.Errorf("apply ACL migration %s: %w", input.filename, err)
			}
			if err := tx.Table("acl_schema_migrations").
				Create(map[string]interface{}{"version": input.version, "checksum": input.checksum}).Error; err != nil {
				return fmt.Errorf("record ACL migration %d: %w", input.version, err)
			}
		}
		return checkSchema(tx)
	})
}
