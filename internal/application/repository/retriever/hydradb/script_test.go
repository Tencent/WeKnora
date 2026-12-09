package hydradb

import (
	"context"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

type scriptDriver struct {
	neo4j.Driver
	script    []*scriptResult
	queries   []string
	params    []map[string]any
	databases []string
	opens     int
}

func (d *scriptDriver) NewSession(_ context.Context, cfg neo4j.SessionConfig) neo4j.Session {
	d.opens++
	d.databases = append(d.databases, cfg.DatabaseName)
	return &scriptSession{driver: d}
}

type scriptSession struct {
	neo4j.Session
	driver *scriptDriver
}

func (s *scriptSession) Run(
	_ context.Context, query string, params map[string]any, _ ...func(*neo4j.TransactionConfig),
) (neo4j.Result, error) {
	s.driver.queries = append(s.driver.queries, query)
	s.driver.params = append(s.driver.params, params)
	if len(s.driver.script) == 0 {
		return &scriptResult{}, nil
	}
	result := s.driver.script[0]
	s.driver.script = s.driver.script[1:]
	return result, nil
}

func (s *scriptSession) Close(context.Context) error { return nil }

type scriptResult struct {
	neo4j.Result
	records []*neo4j.Record
	index   int
}

func (r *scriptResult) Keys() ([]string, error) {
	if len(r.records) == 0 {
		return nil, nil
	}
	return r.records[0].Keys, nil
}

func (r *scriptResult) Next(context.Context) bool {
	if r.index >= len(r.records) {
		return false
	}
	r.index++
	return true
}

func (r *scriptResult) Record() *neo4j.Record { return r.records[r.index-1] }

func (r *scriptResult) Err() error { return nil }

func (r *scriptResult) Consume(context.Context) (neo4j.ResultSummary, error) { return nil, nil }

func idResult(ids ...int64) *scriptResult {
	records := make([]*neo4j.Record, len(ids))
	for i, id := range ids {
		records[i] = &neo4j.Record{Keys: []string{"id"}, Values: []any{id}}
	}
	return &scriptResult{records: records}
}

func nodeRecord(id int64, name, kb, kg, chunks, attributes string) *neo4j.Record {
	return &neo4j.Record{
		Keys: []string{"id", "name", "kb", "kg", "chunks", "attributes"},
		Values: []any{
			id, name, kb, kg, chunks, attributes,
		},
	}
}

func edgeRecord(id int64, name, kb, kg, chunks, attributes, kinds string) *neo4j.Record {
	return &neo4j.Record{
		Keys: []string{"id", "name", "kb", "kg", "chunks", "attributes", "kinds"},
		Values: []any{
			id, name, kb, kg, chunks, attributes, kinds,
		},
	}
}
