package container

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPostgresDSNCredentialsRoundTrip(t *testing.T) {
	passwords := map[string]string{
		"plain":         "secret",
		"space":         "ab cd",
		"leading quote": "'abcd",
		"backslash":     `ab\cd`,
		"mixed":         `a b'c\'d\\ e+f@g:h/i?j#k%l`,
		"empty":         "",
	}

	for name, password := range passwords {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DB_HOST", "db.example.com")
			t.Setenv("DB_PORT", "5433")
			t.Setenv("DB_USER", "we knora")
			t.Setenv("DB_PASSWORD", password)
			t.Setenv("DB_NAME", "weknora")
			t.Setenv("PGPASSWORD", "")
			t.Setenv("PGPASSFILE", t.TempDir()+"/none")

			for kind, dsn := range map[string]string{
				"gorm":    postgresGormDSN(),
				"migrate": postgresMigrateDSN("true"),
			} {
				cfg, err := pgx.ParseConfig(dsn)
				require.NoError(t, err, kind)
				assert.Equal(t, password, cfg.Password, kind)
				assert.Equal(t, "we knora", cfg.User, kind)
				assert.Equal(t, "db.example.com", cfg.Host, kind)
				assert.Equal(t, uint16(5433), cfg.Port, kind)
				assert.Equal(t, "weknora", cfg.Database, kind)
			}
		})
	}
}
