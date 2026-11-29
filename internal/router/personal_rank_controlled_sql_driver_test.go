package router

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func controlledSQLCategory(sql string) string {
	lower := strings.ToLower(sql)
	if strings.Contains(lower, "paradedb.score(") && strings.Contains(lower, "|||") {
		return "bm25"
	}
	if strings.Contains(lower, "<=>") {
		return "vector"
	}
	return "other"
}

type controlledDriverCategory struct {
	Calls                    int `json:"calls"`
	ServerCommandCompletions int `json:"server_command_completions"`
	ServerErrorResponses     int `json:"server_error_responses"`
	UnconfirmedCancellations int `json:"unconfirmed_cancellations"`
	UnconfirmedClientErrors  int `json:"unconfirmed_client_errors"`
	NoCommandTagNoError      int `json:"no_command_tag_no_error"`
}

type controlledDriverSnapshot struct {
	Categories  map[string]controlledDriverCategory  `json:"categories"`
	InFlight    int                                  `json:"in_flight"`
	InvalidEnd  int                                  `json:"invalid_end_events"`
	Outstanding []controlledDriverOutstanding        `json:"outstanding"`
	Statements  map[string]controlledDriverStatement `json:"statements"`
}

type controlledDriverStatement struct {
	Category string                   `json:"category"`
	Callers  []string                 `json:"callers"`
	Counts   controlledDriverCategory `json:"counts"`
}

type controlledDriverOutstanding struct {
	Category        string   `json:"category"`
	StatementSHA256 string   `json:"statement_sha256"`
	Callers         []string `json:"callers"`
}

type controlledDriverSQLCounts struct {
	mu         sync.Mutex
	categories map[string]controlledDriverCategory
	inFlight   int
	invalidEnd int
	active     map[*controlledDriverSpan]bool
	statements map[string]controlledDriverStatement
}

type (
	controlledDriverSpan struct {
		category        string
		statementSHA256 string
		callers         []string
	}
	controlledDriverSpanKey struct{}
)

// This observes pgx calls without changing query text, parameters, transport,
// server logging, permissions or deadlines. It never retains SQL or arguments.
func (c *controlledDriverSQLCounts) TraceQueryStart(
	ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData,
) context.Context {
	category := controlledSQLCategory(data.SQL)
	digest := sha256.Sum256([]byte(data.SQL))
	span := &controlledDriverSpan{category: category, statementSHA256: hex.EncodeToString(digest[:])}
	var pcs [48]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if strings.HasPrefix(frame.Function, "github.com/Tencent/WeKnora/") {
			span.callers = append(span.callers, frame.Function)
		}
		if !more {
			break
		}
	}
	c.mu.Lock()
	if c.categories == nil {
		c.categories = make(map[string]controlledDriverCategory)
	}
	if c.active == nil {
		c.active = make(map[*controlledDriverSpan]bool)
	}
	c.active[span] = true
	if c.statements == nil {
		c.statements = make(map[string]controlledDriverStatement)
	}
	statement := c.statements[span.statementSHA256]
	statement.Category = category
	if statement.Callers == nil {
		statement.Callers = append([]string(nil), span.callers...)
	}
	statement.Counts.Calls++
	c.statements[span.statementSHA256] = statement
	entry := c.categories[category]
	entry.Calls++
	c.categories[category] = entry
	c.inFlight++
	c.mu.Unlock()
	return context.WithValue(ctx, controlledDriverSpanKey{}, span)
}

func (c *controlledDriverSQLCounts) TraceQueryEnd(
	ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData,
) {
	c.mu.Lock()
	defer c.mu.Unlock()
	span, ok := ctx.Value(controlledDriverSpanKey{}).(*controlledDriverSpan)
	if !ok || !c.active[span] || c.inFlight == 0 {
		c.invalidEnd++
		return
	}
	delete(c.active, span)
	c.inFlight--
	entry := c.categories[span.category]
	statement := c.statements[span.statementSHA256]
	var serverError *pgconn.PgError
	switch {
	case data.CommandTag.String() != "":
		entry.ServerCommandCompletions++
		statement.Counts.ServerCommandCompletions++
	case errors.As(data.Err, &serverError):
		entry.ServerErrorResponses++
		statement.Counts.ServerErrorResponses++
	case errors.Is(data.Err, context.Canceled), errors.Is(data.Err, context.DeadlineExceeded):
		entry.UnconfirmedCancellations++
		statement.Counts.UnconfirmedCancellations++
	case data.Err != nil:
		entry.UnconfirmedClientErrors++
		statement.Counts.UnconfirmedClientErrors++
	default:
		entry.NoCommandTagNoError++
		statement.Counts.NoCommandTagNoError++
	}
	c.categories[span.category] = entry
	c.statements[span.statementSHA256] = statement
}

func (c *controlledDriverSQLCounts) reset() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inFlight != 0 {
		return false
	}
	c.categories = make(map[string]controlledDriverCategory)
	c.active = make(map[*controlledDriverSpan]bool)
	c.statements = make(map[string]controlledDriverStatement)
	c.invalidEnd = 0
	return true
}

func (c *controlledDriverSQLCounts) snapshot() controlledDriverSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := controlledDriverSnapshot{
		Categories: make(map[string]controlledDriverCategory), InFlight: c.inFlight, InvalidEnd: c.invalidEnd,
		Statements: make(map[string]controlledDriverStatement),
	}
	for category, value := range c.categories {
		result.Categories[category] = value
	}
	for span := range c.active {
		result.Outstanding = append(result.Outstanding, controlledDriverOutstanding{Category: span.category, StatementSHA256: span.statementSHA256, Callers: append([]string(nil), span.callers...)})
	}
	for digest, statement := range c.statements {
		statement.Callers = append([]string(nil), statement.Callers...)
		result.Statements[digest] = statement
	}
	return result
}

// database/sql can close canceled rows in its own goroutine after the caller
// returns. Wait only for instrumentation completion, without issuing a query or
// changing the measured request deadline or response duration.
func (c *controlledDriverSQLCounts) waitForDrain(ctx context.Context) bool {
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if c.snapshot().InFlight == 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}

func TestControlledSQLDriverDrain(t *testing.T) {
	c := &controlledDriverSQLCounts{}
	span := c.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if c.waitForDrain(canceled) || c.snapshot().InFlight != 1 {
		t.Fatal("a canceled observation must not erase an outstanding call")
	}
	finished := make(chan bool, 1)
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	go func() { finished <- c.waitForDrain(ctx) }()
	c.TraceQueryEnd(span, nil, pgx.TraceQueryEndData{Err: context.Canceled})
	if !<-finished || c.snapshot().Categories["other"].UnconfirmedCancellations != 1 {
		t.Fatal("a delayed canceled row did not drain with its uncertainty retained")
	}
}

func TestControlledSQLDriverAcknowledgments(t *testing.T) {
	c := &controlledDriverSQLCounts{}
	preflight := c.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	if c.reset() {
		t.Fatal("cannot erase an in-flight preflight query")
	}
	c.TraceQueryEnd(preflight, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")})
	if !c.reset() {
		t.Fatal("completed preflight did not drain")
	}
	start := func(sql string, args ...any) context.Context {
		return c.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: sql, Args: args})
	}
	c.TraceQueryEnd(start("SELECT paradedb.score(id) WHERE content ||| $1"), nil,
		pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 0")})
	c.TraceQueryEnd(start("SELECT embedding <=> $1"), nil, pgx.TraceQueryEndData{Err: context.DeadlineExceeded})
	c.TraceQueryEnd(start("SELECT id"), nil, pgx.TraceQueryEndData{Err: &pgconn.PgError{Code: "57014"}})
	c.TraceQueryEnd(start("SELECT $1", "private argument containing <=> paradedb.score(x) |||"), nil,
		pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")})
	c.TraceQueryEnd(start("SELECT 2"), nil, pgx.TraceQueryEndData{})
	c.TraceQueryEnd(start("SELECT 3"), nil, pgx.TraceQueryEndData{Err: errors.New("unconfirmed client error")})
	result := c.snapshot()
	if result.InFlight != 0 || result.InvalidEnd != 0 || result.Categories["bm25"].ServerCommandCompletions != 1 ||
		result.Categories["vector"].UnconfirmedCancellations != 1 || result.Categories["other"].Calls != 4 ||
		result.Categories["other"].ServerErrorResponses != 1 || result.Categories["other"].ServerCommandCompletions != 1 ||
		result.Categories["other"].NoCommandTagNoError != 1 || result.Categories["other"].UnconfirmedClientErrors != 1 {
		t.Fatal("server acknowledgments, parameter isolation or uncertainty counts were misclassified")
	}
}

func TestControlledSQLDriverConcurrentCounts(t *testing.T) {
	c := &controlledDriverSQLCounts{}
	var pending sync.WaitGroup
	for i := 0; i < 100; i++ {
		pending.Go(func() {
			ctx := c.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT id"})
			c.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")})
		})
	}
	pending.Wait()
	result := c.snapshot()
	if result.InFlight != 0 || result.InvalidEnd != 0 || result.Categories["other"].ServerCommandCompletions != 100 {
		t.Fatal("concurrent driver completion events were lost")
	}
	if !c.reset() || len(c.snapshot().Categories) != 0 {
		t.Fatal("preflight counters were not excluded")
	}
}
