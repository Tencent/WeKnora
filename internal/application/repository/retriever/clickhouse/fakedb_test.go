package clickhouse

// 测试用假连接：实现 chConn（clickhouse-go driver.Conn 的仓储依赖子集），
// 记录 Exec/Query/QueryRow/PrepareBatch 的实际 SQL 与参数供形态断言。
// 真实驱动走原生协议，无法用 database/sql 层的 sqlmock 覆盖（且 stdlib
// INSERT 路径存在连接状态缺陷，见包注释），故自建 fake。

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/column"
	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type recorded struct {
	query string
	args  []any
}

type recordedBatch struct {
	query string
	rows  [][]any
	sent  bool
	abort bool
}

type fakeRecorder struct {
	mu       sync.Mutex
	execs    []recorded
	queries  []recorded
	rowQuery []recorded
	batches  []recordedBatch

	// queryHandler 应答 conn.Query（检索、分页扫描、表列表）。
	queryHandler func(query string, args []any) (chdriver.Rows, error)
	// rowHandler 应答 conn.QueryRow（tableExists / count）。缺省时按
	// queryHandler 结果的首行返回。
	rowHandler func(query string, args []any) chdriver.Row
	execErr    error
}

func (f *fakeRecorder) snapshot() (execs, queries []recorded, batches []recordedBatch) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.execs...),
		append([]recorded(nil), f.queries...),
		append([]recordedBatch(nil), f.batches...)
}

func (f *fakeRecorder) recordExec(q string, args []any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execs = append(f.execs, recorded{query: q, args: args})
	return f.execErr
}

type fakeConn struct{ rec *fakeRecorder }

func (c *fakeConn) Exec(_ context.Context, query string, args ...any) error {
	return c.rec.recordExec(query, args)
}

func (c *fakeConn) Query(_ context.Context, query string, args ...any) (chdriver.Rows, error) {
	c.rec.mu.Lock()
	c.rec.queries = append(c.rec.queries, recorded{query: query, args: args})
	h := c.rec.queryHandler
	c.rec.mu.Unlock()
	if h == nil {
		return nil, errors.New("fake: no query handler for " + query)
	}
	return h(query, args)
}

func (c *fakeConn) QueryRow(_ context.Context, query string, args ...any) chdriver.Row {
	c.rec.mu.Lock()
	c.rec.rowQuery = append(c.rec.rowQuery, recorded{query: query, args: args})
	rh := c.rec.rowHandler
	qh := c.rec.queryHandler
	c.rec.mu.Unlock()
	if rh != nil {
		return rh(query, args)
	}
	if qh != nil {
		rows, err := qh(query, args)
		if err != nil {
			return &fakeRow{err: err}
		}
		defer func() { _ = rows.Close() }()
		if rows.Next() {
			vals, err := rawValues(rows)
			if err != nil {
				return &fakeRow{err: err}
			}
			return &fakeRow{vals: append([]any(nil), vals...)}
		}
		return &fakeRow{err: io.EOF}
	}
	return &fakeRow{err: errors.New("fake: no handler for " + query)}
}

func (c *fakeConn) PrepareBatch(_ context.Context, query string,
	_ ...chdriver.PrepareBatchOption,
) (chdriver.Batch, error) {
	c.rec.mu.Lock()
	defer c.rec.mu.Unlock()
	c.rec.batches = append(c.rec.batches, recordedBatch{query: query})
	return &fakeBatch{rec: c.rec, query: query}, nil
}

// rawValues 把 fakeRows 当前行取出为 []any（内部方法，不经接口）。
func rawValues(rows chdriver.Rows) ([]any, error) {
	fr, ok := rows.(*fakeRows)
	if !ok {
		return nil, errors.New("fake: unexpected rows type")
	}
	return fr.vals[fr.pos-1], nil
}

// ---------------------------------------------------------------------------
// fake rows / row / batch
// ---------------------------------------------------------------------------

type fakeRows struct {
	cols []string
	vals [][]any
	pos  int
	err  error
}

func (r *fakeRows) Next() bool {
	r.pos++
	return r.pos <= len(r.vals)
}

func (r *fakeRows) Scan(dest ...any) error {
	vals := r.vals[r.pos-1]
	if len(vals) != len(dest) {
		return errors.New("fake: column count mismatch")
	}
	for i, d := range dest {
		if err := assign(d, vals[i]); err != nil {
			return err
		}
	}
	return nil
}
func (r *fakeRows) ScanStruct(any) error               { return errors.New("fake: unused") }
func (r *fakeRows) ColumnTypes() []chdriver.ColumnType { return nil }
func (r *fakeRows) Totals(...any) error                { return nil }
func (r *fakeRows) Columns() []string                  { return r.cols }
func (r *fakeRows) Close() error                       { return nil }
func (r *fakeRows) Err() error                         { return r.err }

// assign 用反射把 fake 值写入 Scan 目标指针，类型必须精确匹配
// （测试数据构造时即按生产 Scan 目标类型给值）。
func assign(dest, src any) error {
	dv := reflect.ValueOf(dest)
	if dv.Kind() != reflect.Pointer || dv.IsNil() {
		return errors.New("fake: dest must be non-nil pointer")
	}
	sv := reflect.ValueOf(src)
	if !sv.Type().AssignableTo(dv.Elem().Type()) {
		return errors.New("fake: type mismatch scanning " + sv.Type().String() +
			" into " + dv.Elem().Type().String())
	}
	dv.Elem().Set(sv)
	return nil
}

type fakeRow struct {
	vals []any
	err  error
}

func (r *fakeRow) Err() error { return r.err }
func (r *fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(r.vals) != len(dest) {
		return errors.New("fake: row column count mismatch")
	}
	for i, d := range dest {
		if err := assign(d, r.vals[i]); err != nil {
			return err
		}
	}
	return nil
}
func (r *fakeRow) ScanStruct(any) error { return errors.New("fake: unused") }

type fakeBatch struct {
	rec   *fakeRecorder
	query string
	rows  [][]any
	sent  bool
}

func (b *fakeBatch) Append(v ...any) error {
	b.rec.mu.Lock()
	defer b.rec.mu.Unlock()
	for i := range b.rec.batches {
		if b.rec.batches[i].query == b.query && !b.rec.batches[i].sent {
			row := make([]any, len(v))
			copy(row, v)
			b.rec.batches[i].rows = append(b.rec.batches[i].rows, row)
			return nil
		}
	}
	return errors.New("fake: batch not found for " + b.query)
}

func (b *fakeBatch) Send() error {
	b.rec.mu.Lock()
	defer b.rec.mu.Unlock()
	for i := range b.rec.batches {
		if b.rec.batches[i].query == b.query {
			b.rec.batches[i].sent = true
			b.sent = true
		}
	}
	return nil
}

func (b *fakeBatch) Abort() error {
	b.rec.mu.Lock()
	defer b.rec.mu.Unlock()
	for i := range b.rec.batches {
		if b.rec.batches[i].query == b.query {
			b.rec.batches[i].abort = true
		}
	}
	return nil
}

func (b *fakeBatch) AppendStruct(any) error          { return errors.New("fake: unused") }
func (b *fakeBatch) Column(int) chdriver.BatchColumn { return nil }
func (b *fakeBatch) Flush() error                    { return b.Send() }
func (b *fakeBatch) IsSent() bool                    { return b.sent }
func (b *fakeBatch) Rows() int                       { return len(b.rows) }
func (b *fakeBatch) Columns() []column.Interface     { return nil }
func (b *fakeBatch) Close() error                    { return nil }

// ---------------------------------------------------------------------------
// 构造 helpers
// ---------------------------------------------------------------------------

func newTestRepo(t *testing.T) (*clickhouseRepository, *fakeRecorder) {
	t.Helper()
	rec := &fakeRecorder{}
	repo := &clickhouseRepository{
		conn:          &fakeConn{rec: rec},
		database:      "weknora",
		tableBaseName: "weknora_embeddings",
	}
	repo.initializedTables.Store(3, true)
	repo.initializedTables.Store(128, true)
	return repo, rec
}

// defaultHandler 应答常见系统查询：tableExists（QueryRow 路径）与
// listEmbeddingTables（Query 路径）。
func defaultHandler(tableExists bool, dimTables []string) func(string, []any) (chdriver.Rows, error) {
	return func(q string, _ []any) (chdriver.Rows, error) {
		switch {
		case strings.Contains(q, "system.tables WHERE database = ? AND name = ?"):
			var n uint64
			if tableExists {
				n = 1
			}
			return &fakeRows{cols: []string{"count()"}, vals: [][]any{{n}}}, nil
		case strings.Contains(q, "SELECT name FROM system.tables"):
			vals := make([][]any, 0, len(dimTables))
			for _, tn := range dimTables {
				vals = append(vals, []any{tn})
			}
			return &fakeRows{cols: []string{"name"}, vals: vals}, nil
		}
		return nil, errors.New("fake: unhandled query " + q)
	}
}

func retrieveRowsKV() *fakeRows {
	return &fakeRows{
		cols: []string{
			"source_id", "source_type", "chunk_id", "knowledge_id",
			"knowledge_base_id", "tag_id", "is_enabled", "content", "score",
		},
		vals: [][]any{{
			"chunk-1", int32(1), "chunk-1", "kb-1", "base-1", "tag-1",
			uint8(1), "hello", 0.9,
		}},
	}
}
