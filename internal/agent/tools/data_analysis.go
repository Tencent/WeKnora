package tools

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// excelSheetNameColumn is the name of the synthetic column that identifies
// which Excel sheet a row came from when multiple sheets are unioned together.
const excelSheetNameColumn = "__sheet_name"

// legacyXLSMagic is the OLE2/CFB compound-document signature that binary BIFF
// .xls workbooks start with ("D0 CF 11 E0 A1 B1 1A E1").
//
// DuckDB's excel extension only reads the ZIP-based OOXML container
// (.xlsx/.xlsm). A genuine .xls is converted before read_xlsx; if that
// conversion fails, the caller gets an actionable error instead of
// "No xl/workbook.xml found in xlsx file".
var legacyXLSMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// hasLegacyXLSContainer reports whether path holds an OLE2 compound document,
// i.e. a binary BIFF .xls workbook.
//
// The sniff is by content, not by extension: a .xls that is really a renamed
// .xlsx is a ZIP archive and returns false, so it keeps loading through the
// normal read_xlsx path. Unreadable or truncated files also return false and
// are left to DuckDB to report.
func hasLegacyXLSContainer(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	head := make([]byte, len(legacyXLSMagic))
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return bytes.Equal(head, legacyXLSMagic)
}

// These two file-format errors can be shown to the model without exposing
// a storage path, driver statement or row contents.
var (
	errUnsupportedTableFile = errors.New("unsupported file type: use a CSV, XLSX or XLS document")
	errLegacyBinaryXLS      = errors.New(
		"failed to convert legacy binary .xls workbook; re-save as .xlsx or export the sheet as .csv",
	)
)

// sqlSingleQuoteEscape escapes single quotes in a string so it can be safely
// embedded inside a single-quoted SQL literal.
func sqlSingleQuoteEscape(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

// TableLoader manages tables for a single run. Callers select and authorize
// the document before loading it. The schema and query tools share a loader.
type TableLoader struct {
	mu                   sync.RWMutex
	knowledgeBaseService interfaces.KnowledgeBaseService
	fileService          interfaces.FileService
	tenantService        interfaces.TenantService
	db                   *sql.DB
	sessionID            string
	tableNamespace       string
	createdTables        []string        // Cleanup candidates, including failed CREATE attempts
	loadedTables         map[string]bool // CREATE succeeded, even if a subsequent schema read failed
	// localBaseDir is the LOCAL_STORAGE_BASE_DIR value captured at construction
	// time so resolveFileServiceForKnowledge uses the same base path that was
	// used when the local FileService was initialised by DI.  Re-reading the
	// env var at request time can produce a different (or empty) value if the
	// variable was not exported to the sub-process or was set programmatically
	// after startup, causing GetFile to look in the wrong directory (#1040).
	localBaseDir    string
	storageResolver interfaces.StorageBackendResolver
}

// NewTableLoader creates a private namespace for one Agent, QA or ingestion run.
func NewTableLoader(
	knowledgeBaseService interfaces.KnowledgeBaseService,
	tenantService interfaces.TenantService,
	fileService interfaces.FileService,
	db *sql.DB,
	sessionID string,
	storageResolvers ...interfaces.StorageBackendResolver,
) *TableLoader {
	loader := &TableLoader{
		knowledgeBaseService: knowledgeBaseService,
		fileService:          fileService,
		tenantService:        tenantService,
		db:                   db,
		sessionID:            sessionID,
		tableNamespace:       strings.ReplaceAll(uuid.NewString(), "-", ""),
		// Capture LOCAL_STORAGE_BASE_DIR once at construction time so that every
		// call to resolveFileServiceForKnowledge uses the same base path.  The
		// env var is guaranteed to be set (or empty == "/data/files" fallback)
		// when the application starts and the DI container is assembled.
		localBaseDir: strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR")),
	}
	if len(storageResolvers) > 0 {
		loader.storageResolver = storageResolvers[0]
	}
	return loader
}

// recordCreatedTable records a cleanup candidate, not proof that CREATE succeeded.
func (t *TableLoader) recordCreatedTable(tableName string) {
	for _, name := range t.createdTables {
		if name == tableName {
			return
		}
	}
	t.createdTables = append(t.createdTables, tableName)
}

func (t *TableLoader) markTableLoaded(tableName string) {
	if t.loadedTables == nil {
		t.loadedTables = make(map[string]bool)
	}
	t.loadedTables[tableName] = true
}

// Cleanup cleans up the session-specific schema
func (t *TableLoader) Cleanup(ctx context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.createdTables) == 0 {
		logger.Infof(ctx, "[TableLoader] No tables to clean up for session: %s", t.sessionID)
		return
	}

	logger.Infof(ctx, "[TableLoader] Cleaning up %d tables for session: %s", len(t.createdTables), t.sessionID)

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	for _, tableName := range t.createdTables {
		dropSQL := fmt.Sprintf("DROP TABLE IF EXISTS \"%s\"", tableName)
		if _, err := t.db.ExecContext(cleanupCtx, dropSQL); err != nil {
			logger.Errorf(ctx, "[TableLoader] Failed to drop table '%s': %v", tableName, err)
			// Continue to drop other tables even if one fails
			continue
		}
		logger.Infof(ctx, "[TableLoader] Successfully dropped table '%s'", tableName)
	}

	// Reset both cleanup tracking and successful-load state.
	t.createdTables = nil
	t.loadedTables = nil
}

// TableSchema represents the schema information of a table
type TableSchema struct {
	TableName string                 `json:"-"`
	Columns   []ColumnInfo           `json:"columns"`
	RowCount  int64                  `json:"row_count"`
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
}

// ColumnInfo represents information about a single column
type ColumnInfo struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable string `json:"nullable"`
}

// loadFromCSV loads data from a CSV file into a DuckDB table and returns the table schema
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filename: path to the CSV file
//   - tableName: name of the table to create
//
// Returns:
//   - *TableSchema: schema information of the created table
//   - error: any error that occurred during the operation
func (t *TableLoader) loadFromCSV(ctx context.Context, filename string, tableName string) (*TableSchema, error) {
	logger.Infof(ctx, "[TableLoader] Loading CSV file '%s' into table '%s' for session %s",
		filename, tableName, t.sessionID)

	if !t.loadedTables[tableName] {
		csvPath, cleanup, err := prepareCSVForDuckDB(ctx, filename)
		if err != nil {
			return nil, fmt.Errorf("failed to prepare CSV for DuckDB: %w", err)
		}
		defer cleanup()
		// Keep cleanup tracking even if CREATE fails; only successful creation
		// makes the table reusable by a later call.
		t.recordCreatedTable(tableName)
		// Create table from CSV using DuckDB's read_csv_auto function
		// with explicit header detection and VARCHAR coercion to align with
		// Excel loading behavior.
		// Table will be created in the session schema
		createTableSQL := fmt.Sprintf(
			"CREATE TABLE \"%s\" AS SELECT * FROM read_csv_auto('%s', header=true, all_varchar=true)",
			tableName, sqlSingleQuoteEscape(csvPath),
		)

		_, err = t.db.ExecContext(ctx, createTableSQL)
		if err != nil {
			logger.Errorf(ctx, "[TableLoader] Failed to create table from CSV: %v", err)
			return nil, fmt.Errorf("failed to create table from CSV: %w", err)
		}
		t.markTableLoaded(tableName)

		logger.Infof(ctx, "[TableLoader] Successfully created table '%s' from CSV file in session %s",
			tableName, t.sessionID)
	}

	// Get and return the table schema
	return t.loadFromTable(ctx, tableName)
}

// loadFromExcel loads data from an Excel file into a DuckDB table and returns the table schema.
//
// Multi-sheet workbooks are supported: XLSX sheets containing only formatting
// are skipped; rows from the remaining sheets are unioned (UNION ALL BY NAME) into a
// single table. A synthetic '__sheet_name' column is added so downstream SQL
// can filter / aggregate per sheet. If spatial metadata is unavailable, sheet
// names are read from the workbook itself rather than silently omitting sheets.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - filename: path to the Excel file
//   - tableName: name of the table to create
//
// Returns:
//   - *TableSchema: schema information of the created table
//   - error: any error that occurred during the operation
//
// Note: requires the DuckDB 'excel' extension (for read_xlsx). Sheet discovery
// uses 'spatial' (st_read_meta) when available, with OOXML metadata as a fallback.
//
// Binary BIFF .xls workbooks are converted to a temporary .xlsx before DuckDB
// is touched. The excel extension only reads the ZIP-based OOXML container, so
// a real .xls would otherwise surface as "No xl/workbook.xml found in xlsx
// file". A workbook that cannot be converted returns an actionable error.
func (t *TableLoader) loadFromExcel(ctx context.Context, filename string, tableName string) (*TableSchema, error) {
	logger.Infof(ctx, "[TableLoader] Loading Excel file '%s' into table '%s' for session %s",
		filename, tableName, t.sessionID)

	if !t.loadedTables[tableName] {
		if hasLegacyXLSContainer(filename) {
			prepared, cleanup, err := prepareExcelForDuckDB(filename)
			if err != nil {
				logger.Warnf(ctx,
					"[TableLoader] Could not convert legacy binary .xls workbook '%s' (session=%s): %v",
					filename, t.sessionID, err,
				)
				return nil, errLegacyBinaryXLS
			}
			defer cleanup()
			filename = prepared
		}

		t.recordCreatedTable(tableName)
		sheetNames, enumErr := t.listExcelSheets(ctx, filename)
		if enumErr != nil {
			return nil, fmt.Errorf("failed to enumerate Excel worksheets: %w", enumErr)
		}
		if len(sheetNames) > 0 && strings.EqualFold(filepath.Ext(filename), ".xlsx") {
			filtered, err := filterEmptyExcelSheets(ctx, filename, sheetNames)
			switch {
			case err != nil && ctx.Err() != nil:
				return nil, fmt.Errorf("inspect Excel worksheets: %w", err)
			case err != nil:
				// The preflight is best-effort: keep loading every sheet as before.
				logger.Warnf(ctx,
					"[TableLoader] Could not inspect worksheets of '%s' (session=%s): %v. Keeping all sheets.",
					filename, t.sessionID, err,
				)
			case len(filtered) == 0:
				return nil, fmt.Errorf("excel workbook contains no non-empty worksheets")
			default:
				sheetNames = filtered
			}
		}

		var sheetRanges map[string]string
		if len(sheetNames) > 0 {
			detected, err := detectExcelSheetRanges(ctx, filename, sheetNames)
			switch {
			case err != nil && ctx.Err() != nil:
				return nil, fmt.Errorf("inspect Excel headers: %w", err)
			case err != nil:
				logger.Warnf(ctx,
					"[TableLoader] Could not inspect headers of '%s' (session=%s): %v. Using default range.",
					filename, t.sessionID, err,
				)
			default:
				sheetRanges = detected
			}
		}

		createTableSQL := buildExcelCreateTableSQLWithRanges(tableName, filename, sheetNames, sheetRanges)

		if _, err := t.db.ExecContext(ctx, createTableSQL); err != nil {
			logger.Errorf(ctx, "[TableLoader] Failed to create table from Excel (sheets=%v): %v", sheetNames, err)
			return nil, fmt.Errorf("failed to create table from Excel file (sheets=%v): %w", sheetNames, err)
		}
		t.markTableLoaded(tableName)

		logger.Infof(ctx,
			"[TableLoader] Successfully created table '%s' from Excel file in session %s (sheets=%v)",
			tableName, t.sessionID, sheetNames,
		)
	}

	// Get and return the table schema
	return t.loadFromTable(ctx, tableName)
}

// listExcelSheets preserves workbook order and recovers from unavailable or
// empty spatial metadata by reading sheet names from the OOXML container.
func (t *TableLoader) listExcelSheets(ctx context.Context, filename string) ([]string, error) {
	names, metaErr := t.listExcelSheetsFromSpatial(ctx, filename)
	if metaErr == nil && len(names) > 0 {
		return names, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if metaErr == nil {
		metaErr = fmt.Errorf("spatial metadata contains no worksheets")
	}
	names, err := listExcelSheetsFromWorkbook(ctx, filename)
	if err != nil {
		return nil, fmt.Errorf("spatial metadata: %v; workbook metadata: %w", metaErr, err)
	}
	logger.Warnf(ctx,
		"[TableLoader] Using workbook metadata for '%s' after spatial enumeration failed: %v",
		filename, metaErr,
	)
	return names, nil
}

// listExcelSheetsFromSpatial queries DuckDB's spatial st_read_meta function.
//
// st_read_meta returns a single row whose `layers` column is a LIST of
// STRUCTs (one per layer / sheet). We UNNEST that list and project the
// struct's `name` field to get a flat list of sheet names.
func (t *TableLoader) listExcelSheetsFromSpatial(ctx context.Context, filename string) ([]string, error) {
	metaSQL := fmt.Sprintf(
		"SELECT UNNEST(layers).name FROM st_read_meta('%s')",
		sqlSingleQuoteEscape(filename),
	)

	rows, err := t.db.QueryContext(ctx, metaSQL)
	if err != nil {
		return nil, fmt.Errorf("failed to query sheet metadata: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("failed to scan sheet name: %w", err)
		}
		if strings.TrimSpace(name) == "" {
			continue
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating sheet metadata rows: %w", err)
	}
	return names, nil
}

// buildExcelCreateTableSQL assembles the CREATE TABLE statement used by
// loadFromExcel. Exposed at package level (lower-case) to make it trivially
// testable without a live DuckDB connection.
func buildExcelCreateTableSQL(tableName, filename string, sheetNames []string) string {
	return buildExcelCreateTableSQLWithRanges(tableName, filename, sheetNames, nil)
}

// buildExcelCreateTableSQLWithRanges builds the CREATE TABLE statement for
// loadFromExcel, applying an explicit per-sheet cell range (e.g. "A2:D") only
// to sheets where header detection found leading banner/note rows above the
// real header (#5627). Sheets without a range keep the legacy SQL verbatim.
func buildExcelCreateTableSQLWithRanges(
	tableName, filename string, sheetNames []string, sheetRanges map[string]string,
) string {
	escFile := sqlSingleQuoteEscape(filename)

	// Without an explicit sheet selection, retain the default read_xlsx SQL form.
	if len(sheetNames) == 0 {
		readExpr := buildExcelReadXLSXCall(escFile, "", sheetRanges[""])
		return fmt.Sprintf("CREATE TABLE \"%s\" AS SELECT * FROM %s", tableName, readExpr)
	}

	// Single sheet: keep it simple but still tag the source for consistency
	// with the multi-sheet path.
	if len(sheetNames) == 1 {
		sheet := sheetNames[0]
		escSheet := sqlSingleQuoteEscape(sheet)
		readExpr := buildExcelReadXLSXCall(escFile, escSheet, sheetRanges[sheet])
		return fmt.Sprintf(
			"CREATE TABLE \"%s\" AS SELECT *, '%s' AS %s FROM %s",
			tableName, escSheet, excelSheetNameColumn, readExpr,
		)
	}

	// Multiple sheets: UNION ALL BY NAME tolerates schema differences
	// between sheets (missing columns become NULL, conflicting types are
	// widened).
	parts := make([]string, 0, len(sheetNames))
	for _, sheet := range sheetNames {
		escSheet := sqlSingleQuoteEscape(sheet)
		readExpr := buildExcelReadXLSXCall(escFile, escSheet, sheetRanges[sheet])
		parts = append(parts, fmt.Sprintf(
			"SELECT *, '%s' AS %s FROM %s",
			escSheet, excelSheetNameColumn, readExpr,
		))
	}
	return fmt.Sprintf(
		"CREATE TABLE \"%s\" AS %s",
		tableName,
		strings.Join(parts, "\nUNION ALL BY NAME\n"),
	)
}

func buildExcelReadXLSXCall(escFile, escSheet, cellRange string) string {
	args := make([]string, 0, 6)
	args = append(args, fmt.Sprintf("'%s'", escFile))
	if escSheet != "" {
		args = append(args, fmt.Sprintf("sheet = '%s'", escSheet))
	}
	if cellRange != "" {
		args = append(args, fmt.Sprintf("range = '%s'", sqlSingleQuoteEscape(cellRange)))
	}
	args = append(args, "header=true", "all_varchar=true")
	if cellRange != "" && !excelRangeHasEndRow(cellRange) {
		// DuckDB sets stop_at_empty=false whenever range is explicit, which
		// would emit trailing NULL rows up to Excel's 1M-row limit for open
		// ranges like "A2:D".
		args = append(args, "stop_at_empty=true")
	}
	call := fmt.Sprintf("read_xlsx(%s)", strings.Join(args, ", "))
	if cellRange != "" && excelRangeHasEndRow(cellRange) {
		return fmt.Sprintf("(SELECT * FROM %s WHERE list_count([*COLUMNS(*)]) > 0)", call)
	}
	return call
}

func excelRangeHasEndRow(cellRange string) bool {
	colon := strings.LastIndexByte(cellRange, ':')
	if colon < 0 {
		return false
	}
	for i := colon + 1; i < len(cellRange); i++ {
		if cellRange[i] >= '0' && cellRange[i] <= '9' {
			return true
		}
	}
	return false
}

// LoadFromKnowledge loads data from a Knowledge entity into a DuckDB table and returns the table schema.
// It automatically determines the file type and calls the appropriate loading method.
//
// The source file is first materialized to a local temp file via FileService.GetFile
// so DuckDB's st_read / read_xlsx / read_csv_auto can open it directly. This
// side-steps provider-specific URL schemes (e.g. the local:// URL returned by
// the local file service) that DuckDB's extensions cannot resolve on their own.
//
// Parameters:
//   - ctx: context for cancellation and timeout
//   - knowledge: the Knowledge entity containing file information
//
// Returns:
//   - *TableSchema: schema information of the created table
//   - error: any error that occurred during the operation
func (t *TableLoader) LoadFromKnowledge(ctx context.Context, knowledge *types.Knowledge) (*TableSchema, error) {
	if knowledge == nil {
		return nil, fmt.Errorf("knowledge cannot be nil")
	}
	fileType := strings.ToLower(strings.TrimSpace(knowledge.FileType))
	if fileType != "csv" && fileType != "xls" && fileType != "xlsx" {
		return nil, errUnsupportedTableFile
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	tableName := t.tableName(knowledge)
	if t.loadedTables[tableName] {
		return t.loadFromTable(ctx, tableName)
	}

	logger.Infof(ctx, "[TableLoader] Loading knowledge '%s' (type: %s) into table '%s' for session %s",
		knowledge.ID, fileType, tableName, t.sessionID)

	localPath, cleanup, err := t.materializeKnowledgeFile(ctx, knowledge)
	if err != nil {
		return nil, fmt.Errorf("failed to materialize knowledge '%s' for DuckDB: %w", knowledge.ID, err)
	}
	defer cleanup()

	if fileType == "csv" {
		return t.loadFromCSV(ctx, localPath, tableName)
	}
	return t.loadFromExcel(ctx, localPath, tableName)
}

// materializeKnowledgeFile copies the knowledge's backing blob into a fresh
// temp file on the local filesystem so DuckDB can open it with ordinary path
// semantics. It returns the temp path and a cleanup closure that removes the
// temp file; the closure is always safe to call and is a no-op on failure.
//
// This hides storage-backend-specific URL schemes (local://, oss://, s3://,
// minio://, cos://, …) behind the FileService.GetFile abstraction, so the
// table loader works identically across deployments.
func (t *TableLoader) materializeKnowledgeFile(
	ctx context.Context, knowledge *types.Knowledge,
) (string, func(), error) {
	noop := func() {}

	reader, err := t.resolveFileServiceForKnowledge(ctx, knowledge).GetFile(ctx, knowledge.FilePath)
	if err != nil {
		return "", noop, fmt.Errorf("failed to open file for knowledge '%s': %w", knowledge.ID, err)
	}
	defer func() { _ = reader.Close() }()

	// Preserve the file extension so DuckDB's format auto-detection still
	// works (e.g. the CSV reader expects .csv, xlsx reader expects .xlsx).
	suffix := ""
	if ext := strings.ToLower(strings.TrimSpace(knowledge.FileType)); ext != "" {
		suffix = "." + ext
	}

	tmp, err := os.CreateTemp("", "weknora-data-analysis-*"+suffix)
	if err != nil {
		return "", noop, fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		// Best-effort cleanup; a missing file is fine, any other error is
		// only logged to avoid masking the original operation's result.
		if err := os.Remove(tmpPath); err != nil && !os.IsNotExist(err) {
			logger.Warnf(ctx, "[TableLoader] Failed to remove temp file %s: %v", tmpPath, err)
		}
	}

	if _, err := io.Copy(tmp, materializationReader{ctx: ctx, reader: reader}); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", noop, fmt.Errorf("failed to copy knowledge '%s' to temp file: %w", knowledge.ID, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", noop, fmt.Errorf("failed to finalize temp file for knowledge '%s': %w", knowledge.ID, err)
	}

	logger.Infof(ctx, "[TableLoader] Materialized knowledge '%s' to temp file %s for session %s",
		knowledge.ID, tmpPath, t.sessionID)

	return tmpPath, cleanup, nil
}

type materializationReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r materializationReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	if contextErr := r.ctx.Err(); contextErr != nil {
		return n, contextErr
	}
	return n, err
}

// loadFromTable retrieves the schema information of an existing table
// Parameters:
//   - ctx: context for cancellation and timeout
//   - tableName: name of the table to query
//
// Returns:
//   - *TableSchema: schema information of the table
//   - error: any error that occurred during the operation
//
// Note: This function does NOT create the table, it only retrieves schema information
func (t *TableLoader) loadFromTable(ctx context.Context, tableName string) (*TableSchema, error) {
	logger.Infof(ctx, "[TableLoader] Getting schema for table '%s' in session %s", tableName, t.sessionID)

	// Query to get column information using PRAGMA table_info or DESCRIBE
	schemaSQL := fmt.Sprintf("DESCRIBE \"%s\"", tableName)

	rows, err := t.db.QueryContext(ctx, schemaSQL)
	if err != nil {
		logger.Errorf(ctx, "[TableLoader] Failed to get table schema: %v", err)
		return nil, fmt.Errorf("failed to get table schema: %w", err)
	}
	defer func() { _ = rows.Close() }()

	// Parse column information
	columns := make([]ColumnInfo, 0)
	for rows.Next() {
		var colName, colType, nullable string
		var extra1, extra2, extra3 interface{} // DuckDB DESCRIBE may return additional columns

		// Try to scan with different column counts
		err := rows.Scan(&colName, &colType, &nullable, &extra1, &extra2, &extra3)
		if err != nil {
			// Try with fewer columns
			err = rows.Scan(&colName, &colType, &nullable)
			if err != nil {
				logger.Errorf(ctx, "[TableLoader] Failed to scan column info: %v", err)
				return nil, fmt.Errorf("failed to scan column info: %w", err)
			}
		}

		columns = append(columns, ColumnInfo{
			Name:     colName,
			Type:     colType,
			Nullable: nullable,
		})
	}

	if err := rows.Err(); err != nil {
		logger.Errorf(ctx, "[TableLoader] Error iterating schema rows: %v", err)
		return nil, fmt.Errorf("error iterating schema rows: %w", err)
	}

	// Get row count
	countSQL := fmt.Sprintf("SELECT COUNT(*) FROM \"%s\"", tableName)
	var rowCount int64
	if err := t.db.QueryRowContext(ctx, countSQL).Scan(&rowCount); err != nil {
		logger.Errorf(ctx, "[TableLoader] Failed to get row count: %v", err)
		return nil, fmt.Errorf("failed to get row count: %w", err)
	}

	schema := &TableSchema{
		TableName: tableName,
		Columns:   columns,
		RowCount:  rowCount,
		Metadata: map[string]interface{}{
			"column_count": len(columns),
			"session_id":   t.sessionID,
		},
	}

	logger.Infof(ctx, "[TableLoader] Retrieved schema for table '%s' in session %s: %d columns, %d rows",
		tableName, t.sessionID, len(columns), rowCount)

	return schema, nil
}

func (t *TableLoader) tableName(knowledge *types.Knowledge) string {
	// The DuckDB pool is shared by agent turns and background extraction.
	// A document-only (or session-only) name lets overlapping runs collide
	// during CREATE and lets one run's Cleanup drop another run's table.
	// Keep identifiers independent of the character set in a document ID.
	return fmt.Sprintf("k_%s_%x", t.tableNamespace, knowledge.ID)
}

// Description returns the model-facing schema, without the physical table name.
func (t *TableSchema) Description() string {
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("Columns: %d\n", len(t.Columns)))
	builder.WriteString(fmt.Sprintf("Rows: %d\n\n", t.RowCount))
	builder.WriteString("Column info:\n")

	for _, col := range t.Columns {
		builder.WriteString(fmt.Sprintf("- %s (%s)\n", col.Name, col.Type))
	}

	return builder.String()
}

// resolveFileServiceForKnowledge resolves a provider-specific FileService based on the knowledge file path.
// It falls back to the injected default service when provider/config cannot be resolved.
func (t *TableLoader) resolveFileServiceForKnowledge(
	ctx context.Context, knowledge *types.Knowledge,
) interfaces.FileService {
	if knowledge == nil {
		logger.Warnf(ctx, "[TableLoader][storage] fallback default: session_id=%s reason=knowledge_nil", t.sessionID)
		return t.fileService
	}

	kbID := strings.TrimSpace(knowledge.KnowledgeBaseID)
	var kb *types.KnowledgeBase
	if t.knowledgeBaseService != nil && kbID != "" {
		var err error
		kb, err = t.knowledgeBaseService.GetKnowledgeBaseByID(ctx, kbID)
		if err != nil {
			logger.Warnf(ctx, "[TableLoader][storage] get kb failed, fallback default: "+
				"session_id=%s knowledge_id=%s kb_id=%s err=%v",
				t.sessionID, knowledge.ID, kbID, err)
			return t.fileService
		}
	}
	if kb == nil && kbID != "" {
		logger.Infof(ctx, "[TableLoader][storage] kb not found, fallback default: "+
			"session_id=%s knowledge_id=%s kb_id=%s",
			t.sessionID, knowledge.ID, kbID)
		return t.fileService
	}

	provider := ""
	backendID, _, _ := types.ParseStorageBackendPath(knowledge.FilePath)
	if kb != nil {
		provider = kb.GetStorageProvider()
		if backendID == "" && kb.StorageBackendID != nil {
			backendID = strings.TrimSpace(*kb.StorageBackendID)
		}
	}
	tenant, _ := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
	if kb != nil && kb.TenantID > 0 && (tenant == nil || tenant.ID != kb.TenantID) {
		// A shared KB is read in the viewer's request context, but its storage
		// backend is scoped to the KB owner's tenant. Resolve storage with the
		// owner tenant without changing the caller's authorization context.
		ownerTenantID := kb.TenantID
		tenant = &types.Tenant{ID: ownerTenantID}
		if t.tenantService != nil {
			resolvedTenant, err := t.tenantService.GetTenantByID(ctx, ownerTenantID)
			if err != nil {
				logger.Warnf(ctx,
					"[TableLoader][storage] get KB owner tenant failed: "+
						"session_id=%s knowledge_id=%s kb_id=%s tenant_id=%d err=%v",
					t.sessionID, knowledge.ID, kbID, ownerTenantID, err)
			} else if resolvedTenant != nil && resolvedTenant.ID == ownerTenantID {
				tenant = resolvedTenant
			} else {
				logger.Warnf(ctx,
					"[TableLoader][storage] KB owner tenant lookup returned no matching tenant: "+
						"session_id=%s knowledge_id=%s kb_id=%s tenant_id=%d",
					t.sessionID, knowledge.ID, kbID, ownerTenantID)
			}
		}
		logger.Infof(ctx,
			"[TableLoader][storage] resolving KB storage as owner tenant: "+
				"session_id=%s knowledge_id=%s kb_id=%s tenant_id=%d",
			t.sessionID, knowledge.ID, kbID, ownerTenantID)
	} else if tenant == nil {
		tenantID := uint64(0)
		if tid, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok {
			tenantID = tid
		}
		if tenantID == 0 && kb != nil {
			tenantID = knowledge.TenantID
		}
		if tenantID > 0 && t.tenantService != nil {
			resolvedTenant, err := t.tenantService.GetTenantByID(ctx, tenantID)
			if err != nil {
				logger.Warnf(ctx, "[TableLoader][storage] get tenant failed: "+
					"session_id=%s knowledge_id=%s kb_id=%s tenant_id=%d err=%v",
					t.sessionID, knowledge.ID, kbID, tenantID, err)
			} else if resolvedTenant != nil {
				tenant = resolvedTenant
				logger.Infof(ctx, "[TableLoader][storage] resolved tenant from service: "+
					"session_id=%s knowledge_id=%s kb_id=%s tenant_id=%d",
					t.sessionID, knowledge.ID, kbID, tenantID)
			}
		}
	}
	if provider == "" && tenant != nil && tenant.StorageEngineConfig != nil {
		provider = strings.ToLower(strings.TrimSpace(tenant.StorageEngineConfig.DefaultProvider))
	}
	// The resolver also handles workspace defaults without a legacy provider.
	if t.storageResolver != nil && tenant != nil {
		resolvedSvc, resolvedProvider, err := t.storageResolver.ResolveFileService(
			ctx, tenant, backendID, provider, t.localBaseDir,
		)
		if err == nil {
			logger.Infof(ctx, "[TableLoader][storage] resolved storage backend: "+
				"session_id=%s knowledge_id=%s kb_id=%s backend_id=%s provider=%s",
				t.sessionID, knowledge.ID, kbID, backendID, resolvedProvider)
			return resolvedSvc
		}
		logger.Warnf(ctx, "[TableLoader][storage] resolve storage backend failed, trying legacy config: "+
			"session_id=%s knowledge_id=%s kb_id=%s backend_id=%s provider=%s err=%v",
			t.sessionID, knowledge.ID, kbID, backendID, provider, err)
	}

	if provider == "" || tenant == nil || tenant.StorageEngineConfig == nil {
		hasTenantStorageConfig := tenant != nil && tenant.StorageEngineConfig != nil
		logger.Infof(ctx, "[TableLoader][storage] fallback default: "+
			"session_id=%s knowledge_id=%s kb_id=%s provider=%q tenant_cfg=%t",
			t.sessionID, knowledge.ID, kbID, provider, hasTenantStorageConfig)
		return t.fileService
	}

	storageConfig := tenant.StorageEngineConfig
	// Use the localBaseDir captured at construction time rather than re-reading
	// LOCAL_STORAGE_BASE_DIR from os.Getenv here.  Reading the env var at
	// request-handling time can produce an empty string (or the wrong value)
	// when the variable was set programmatically before startup or is absent
	// from the process environment of the DI-constructed sub-component, causing
	// the newly created local FileService to use the /data/files fallback
	// instead of the configured path and therefore fail to locate files (#1040).
	baseDir := t.localBaseDir

	resolvedSvc, resolvedProvider, err := filesvc.NewFileServiceFromStorageConfig(provider, storageConfig, baseDir)
	if err != nil {
		logger.Warnf(ctx, "[TableLoader][storage] create file service failed, fallback default: "+
			"session_id=%s knowledge_id=%s kb_id=%s provider=%s err=%v",
			t.sessionID, knowledge.ID, kbID, provider, err)
		return t.fileService
	}

	logger.Infof(ctx, "[TableLoader][storage] resolved file service: "+
		"session_id=%s knowledge_id=%s kb_id=%s provider=%s",
		t.sessionID, knowledge.ID, kbID, resolvedProvider)
	return resolvedSvc
}
