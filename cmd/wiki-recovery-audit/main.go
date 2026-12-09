// wiki-recovery-audit exports read-only source/page/checkpoint evidence.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func run() error {
	tenant := flag.Uint64("tenant", 0, "exact owning tenant")
	kb := flag.String("kb", "", "exact knowledge base UUID")
	deadline := flag.Duration("deadline", time.Minute, "read-only audit timeout (maximum two minutes)")
	flag.Parse()
	if *tenant == 0 || *kb == "" || *deadline <= 0 || *deadline > 2*time.Minute {
		return errors.New("exact tenant, KB and bounded audit deadline required")
	}
	db, err := gorm.Open(postgres.Open(os.Getenv("WIKI_REGEN_POSTGRES_DSN")),
		&gorm.Config{Logger: logger.Discard})
	if err != nil {
		return errors.New("cannot open audit database")
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer func() { _ = pool.Close() }()
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), *deadline)
	defer cancel()
	result, err := repository.AuditWikiRecovery(ctx, db, *tenant, *kb)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
