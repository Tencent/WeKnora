package database

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const defaultPostgresSSLMode = "disable"

// validPostgresSSLModes is the intersection of modes supported by both GORM's
// pgx/v5 driver and golang-migrate's lib/pq driver (lib/pq rejects allow and
// prefer, which would silently fail startup migrations).
var validPostgresSSLModes = map[string]struct{}{
	"disable":     {},
	"require":     {},
	"verify-ca":   {},
	"verify-full": {},
}

// ResolvePostgresSSLMode reads DB_SSLMODE and validates it against the modes
// supported by both GORM (pgx/v5) and golang-migrate (lib/pq). An empty value
// defaults to "disable" for backward compatibility with existing deployments.
func ResolvePostgresSSLMode() (string, error) {
	return ParsePostgresSSLMode(os.Getenv("DB_SSLMODE"))
}

// ParsePostgresSSLMode validates a PostgreSQL sslmode value, defaulting empty
// strings to "disable".
func ParsePostgresSSLMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return defaultPostgresSSLMode, nil
	}
	if _, ok := validPostgresSSLModes[mode]; !ok {
		return "", fmt.Errorf(
			"invalid DB_SSLMODE %q: must be one of disable, require, verify-ca, verify-full",
			raw,
		)
	}
	return mode, nil
}

// BuildPostgresGORMDSN builds a libpq key=value DSN with validated sslmode and
// UTC timezone. Empty connection fields are omitted so pgx/v5 falls back to
// standard libpq defaults (e.g. port 5432) instead of failing on port=”.
func BuildPostgresGORMDSN(host, port, user, password, dbName, sslMode string) string {
	parts := make([]string, 0, 7)
	appendKV := func(k, v string) {
		if v == "" {
			return
		}
		parts = append(parts, k+"="+quoteLibpqValue(v))
	}
	appendKV("host", host)
	appendKV("port", port)
	appendKV("user", user)
	appendKV("password", password)
	appendKV("dbname", dbName)
	appendKV("sslmode", sslMode)
	if (sslMode == "verify-ca" || sslMode == "verify-full") &&
		strings.TrimSpace(os.Getenv("PGSSLROOTCERT")) == "" {
		if rootCert := defaultPostgresRootCertPath(); rootCert != "" {
			appendKV("sslrootcert", rootCert)
		}
	}
	parts = append(parts, "TimeZone=UTC")
	return strings.Join(parts, " ")
}

// BuildPostgresURL builds a postgres:// URL with properly escaped credentials
// and query parameters for golang-migrate (lib/pq).
//
// For sslmode=verify-ca, lib/pq v1.10.9 defaults sslsni=1 and passes the SNI
// ServerName into x509.VerifyOptions.DNSName, accidentally rejecting valid CA
// chains when connecting via an internal DNS alias outside the cert's SANs
// (whereas GORM's pgx/v5 only verifies the CA chain). Setting sslsni=0 when
// PGSSLSNI is unset aligns verify-ca semantics across both drivers. Similarly,
// when PGSSLROOTCERT is unset and ~/.postgresql/root.crt exists, pass it as
// sslrootcert so lib/pq matches pgx/v5's default CA loading.
func BuildPostgresURL(user, password, host, port, dbName, sslMode, skipEmbedding string) string {
	u := &url.URL{
		Scheme: "postgres",
		Host:   formatPostgresHostPort(host, port),
		Path:   "/" + dbName,
	}
	if user != "" || password != "" {
		u.User = url.UserPassword(user, password)
	}
	q := url.Values{}
	q.Set("sslmode", sslMode)
	if sslMode == "verify-ca" && strings.TrimSpace(os.Getenv("PGSSLSNI")) == "" {
		q.Set("sslsni", "0")
	}
	if (sslMode == "verify-ca" || sslMode == "verify-full") &&
		strings.TrimSpace(os.Getenv("PGSSLROOTCERT")) == "" {
		if rootCert := defaultPostgresRootCertPath(); rootCert != "" {
			q.Set("sslrootcert", rootCert)
		}
	}
	if skipEmbedding != "" {
		q.Set("options", "-c app.skip_embedding="+skipEmbedding)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func defaultPostgresRootCertPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	p := filepath.Join(home, ".postgresql", "root.crt")
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return p
	}
	return ""
}

func formatPostgresHostPort(host, port string) string {
	if port == "" {
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			return "[" + host + "]"
		}
		return host
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host + ":" + port
	}
	return net.JoinHostPort(host, port)
}

func quoteLibpqValue(v string) string {
	if v == "" {
		return "''"
	}
	needsQuote := strings.ContainsAny(v, " \t\r\n'\\")
	if !needsQuote {
		return v
	}
	replacer := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	return "'" + replacer.Replace(v) + "'"
}
