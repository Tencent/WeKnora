package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPhysicalModelLedgerPostgres(t *testing.T) {
	dsn := os.Getenv("PHYSICAL_CALL_TEST_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("REQUIRE_PHYSICAL_CALL_POSTGRES") == "1" {
			t.Fatal("synthetic PostgreSQL DSN required")
		}
		t.Skip("synthetic PostgreSQL integration DSN not configured")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pool.Close() }()
	pool.SetMaxOpenConns(1)
	var database string
	if err := pool.QueryRow("SELECT current_database()").Scan(&database); err != nil {
		t.Fatal(err)
	}
	if database != "physical_call_test" {
		t.Fatal("refuse non-synthetic database")
	}
	schema := fmt.Sprintf("physical_test_%d", time.Now().UnixNano())
	if err := db.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP SCHEMA " + schema + " CASCADE")
	if err := db.Exec("SET search_path TO " + schema).Error; err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile(
		filepath.Join("..", "..", "..", "migrations", "versioned", "003053_physical_model_calls.up.sql"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(string(migration)).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	recorder := NewPhysicalModelRecorder(db)
	newCall := func(id string) physicalcall.Started {
		return physicalcall.Started{
			PhysicalCallID: id,
			StartedAt:      time.Now().UTC(),
			Metadata: physicalcall.Metadata{
				TenantID:           1,
				LogicalOperationID: "same-logical-operation",
				ModelID:            "synthetic-only",
			},
		}
	}
	t.Run("same_logical_operation_has_distinct_physical_rows", func(t *testing.T) {
		for _, id := range []string{"call-one", "call-two"} {
			if err := recorder.Start(ctx, newCall(id)); err != nil {
				t.Fatal(err)
			}
		}
		var count int64
		if err := db.Table("physical_model_calls").Where(
			"logical_operation_id=?",
			"same-logical-operation",
		).Count(&count).Error; err != nil ||
			count != 2 {
			t.Fatalf("physical rows=%d err=%v", count, err)
		}
	})
	t.Run("headers_survive_restart_before_body_consumed", func(t *testing.T) {
		if err := recorder.RequestWritten(ctx, "call-two", time.Now().UTC(), ""); err != nil {
			t.Fatal(err)
		}
		if err := recorder.ResponseHeaders(
			ctx,
			physicalcall.Headers{
				PhysicalCallID:    "call-two",
				ReceivedAt:        time.Now().UTC(),
				HTTPStatus:        200,
				ProviderRequestID: "synthetic-provider-id",
			},
		); err != nil {
			t.Fatal(err)
		}
		var provider string
		var terminal sql.NullTime
		if err := pool.QueryRow(
			"SELECT provider_request_id,response_received_at FROM physical_model_calls "+
				"WHERE physical_call_id='call-two'",
		).Scan(&provider, &terminal); err != nil {
			t.Fatal(err)
		}
		if provider != "synthetic-provider-id" || terminal.Valid {
			t.Fatal("provider correlation lost or body fabricated complete")
		}
	})
	t.Run("restart_retains_unknown_outcomes", func(t *testing.T) {
		afterRestart := NewPhysicalModelRecorder(db)
		var count int64
		if err := db.Table("physical_model_calls").Where("response_received_at IS NULL").
			Count(&count).Error; err != nil ||
			count != 2 {
			t.Fatalf("unfinished=%d err=%v", count, err)
		}
		if err := afterRestart.Finish(
			ctx,
			physicalcall.Finished{
				PhysicalCallID: "call-one",
				FinishedAt:     time.Now().UTC(),
				Outcome:        "http_success",
			},
		); err == nil {
			t.Fatal("new process settled old owner's unknown call")
		}
	})
	t.Run("missing_usage_persists_SQL_NULL", func(t *testing.T) {
		if err := recorder.Finish(
			ctx,
			physicalcall.Finished{
				PhysicalCallID: "call-one",
				FinishedAt:     time.Now().UTC(),
				Outcome:        "transport_failed",
				ErrorClass:     "timeout",
			},
		); err != nil {
			t.Fatal(err)
		}
		var in, out, cache sql.NullInt64
		if err := pool.QueryRow("SELECT input_tokens,output_tokens,cached_input_tokens "+
			"FROM physical_model_calls WHERE physical_call_id='call-one'").Scan(&in, &out, &cache); err != nil {
			t.Fatal(err)
		}
		if in.Valid || out.Valid || cache.Valid {
			t.Fatal("unknown usage replaced with zero")
		}
	})
	t.Run("terminal_write_is_not_repeatable_or_cross_owner", func(t *testing.T) {
		if err := recorder.Finish(
			ctx,
			physicalcall.Finished{
				PhysicalCallID: "call-one",
				FinishedAt:     time.Now().UTC(),
				Outcome:        "http_success",
			},
		); err == nil {
			t.Fatal("terminal evidence overwritten")
		}
	})
	t.Run("concurrent_physical_calls_remain_independent", func(t *testing.T) {
		var wg sync.WaitGroup
		errors := make(chan error, 16)
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				id := fmt.Sprintf("parallel-%d", i)
				if err := recorder.Start(ctx, newCall(id)); err != nil {
					errors <- err
					return
				}
				errors <- recorder.Finish(
					ctx,
					physicalcall.Finished{
						PhysicalCallID: id,
						FinishedAt:     time.Now().UTC(),
						Outcome:        "http_success",
						BodyComplete:   true,
					},
				)
			}(i)
		}
		wg.Wait()
		close(errors)
		for err := range errors {
			if err != nil {
				t.Fatal(err)
			}
		}
		var count int64
		if err := db.Table("physical_model_calls").Where(
			"physical_call_id LIKE ? AND outcome=?",
			"parallel-%",
			"http_success",
		).Count(&count).Error; err != nil ||
			count != 16 {
			t.Fatalf("terminal rows=%d err=%v", count, err)
		}
	})
	t.Run("metadata_has_no_prompt_or_credentials_columns", func(t *testing.T) {
		var data string
		if err := pool.QueryRow(
			"SELECT metadata::text FROM physical_model_calls WHERE physical_call_id='call-one'",
		).Scan(&data); err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"Authorization", "api_key", "response_body", "prompt_body"} {
			if strings.Contains(data, field) {
				t.Fatal("unexpected raw field")
			}
		}
	})
	t.Run("replay_admission_survives_owner_restart", func(t *testing.T) {
		for _, outcome := range []string{
			"outcome_unknown", "response_incomplete", "http_success", "request_not_sent", "http_error",
		} {
			t.Run(outcome, func(t *testing.T) {
				first := newCall("guard-first-" + outcome)
				first.Metadata.ReplayKey = "guard-" + outcome
				if err := recorder.Start(ctx, first); err != nil {
					t.Fatal(err)
				}
				if outcome != "outcome_unknown" {
					status := 429
					if err := recorder.Finish(ctx, physicalcall.Finished{
						PhysicalCallID: first.PhysicalCallID, FinishedAt: time.Now().UTC(),
						Outcome: outcome, HTTPStatus: &status, BodyComplete: true,
						ProviderRequestID: "retained-request",
					}); err != nil {
						t.Fatal(err)
					}
				}
				retry := first
				retry.PhysicalCallID = "guard-retry-" + outcome
				retry.Metadata.LogicalOperationID = "document-recovery-new-event"
				err := NewPhysicalModelRecorder(db).Start(ctx, retry)
				safe := outcome == "request_not_sent" || outcome == "http_error"
				if safe && err != nil {
					t.Fatal("safe retry rejected", err)
				}
				if !safe && !errors.Is(err, physicalcall.ErrOutcomeUnknown) {
					t.Fatal("unknown/successful paid attempt replayed", err)
				}
				if !safe {
					retry.PhysicalCallID = "new-" + outcome
					retry.Metadata.ReplayKey += "-real-source-update"
					if err := NewPhysicalModelRecorder(db).Start(ctx, retry); err != nil {
						t.Fatal("independent real update incorrectly blocked", err)
					}
				}
			})
		}
	})
	t.Run("concurrent_replay_only_one_admission", func(t *testing.T) {
		var wg sync.WaitGroup
		results := make(chan error, 8)
		for i := range 8 {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				parallelDB, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
				if err != nil {
					results <- err
					return
				}
				parallelPool, err := parallelDB.DB()
				if err != nil {
					results <- err
					return
				}
				defer func() { _ = parallelPool.Close() }()
				parallelPool.SetMaxOpenConns(1)
				if err := parallelDB.Exec("SET search_path TO " + schema).Error; err != nil {
					results <- err
					return
				}
				call := newCall(fmt.Sprintf("guard-race-%d", i))
				call.Metadata.ReplayKey = "one-paid-operation"
				results <- NewPhysicalModelRecorder(parallelDB).Start(ctx, call)
			}(i)
		}
		wg.Wait()
		close(results)
		admitted := 0
		for err := range results {
			if err == nil {
				admitted++
			} else if !errors.Is(err, physicalcall.ErrOutcomeUnknown) {
				t.Fatal(err)
			}
		}
		if admitted != 1 {
			t.Fatalf("physical admissions=%d; want exactly one", admitted)
		}
	})
}
