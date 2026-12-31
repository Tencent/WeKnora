package repository

import (
	"crypto/rand"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// LoadOrCreateTaskSigningKey shares the same random secret across restarts
// and replicas. Redis must never be the authority for its own task signatures.
func LoadOrCreateTaskSigningKey(db *gorm.DB) ([]byte, error) {
	if db == nil {
		return nil, errors.New("no database for task signing key")
	}
	// Do not log the key in SQL traces, including on a failed insert.
	db = db.Session(&gorm.Session{Logger: logger.Discard})
	candidate := make([]byte, 32)
	if _, err := rand.Read(candidate); err != nil {
		return nil, err
	}
	if err := db.Exec("INSERT INTO asynq_signing_key (id, secret) VALUES (1, ?) ON CONFLICT (id) DO NOTHING",
		candidate).Error; err != nil {
		return nil, err
	}
	var key []byte
	if err := db.Raw("SELECT secret FROM asynq_signing_key WHERE id = 1").Row().Scan(&key); err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("invalid persisted task signing key")
	}
	return key, nil
}
