package database

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/binary"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestParsePostgresSSLMode(t *testing.T) {
	valid := []struct {
		raw  string
		want string
	}{
		{"", "disable"},
		{"   ", "disable"},
		{"disable", "disable"},
		{"require", "require"},
		{" REQUIRE ", "require"},
		{"verify-ca", "verify-ca"},
		{"VERIFY-FULL", "verify-full"},
	}
	for _, tc := range valid {
		got, err := ParsePostgresSSLMode(tc.raw)
		if err != nil {
			t.Fatalf("ParsePostgresSSLMode(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("ParsePostgresSSLMode(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// allow and prefer are rejected by golang-migrate's lib/pq driver;
	// accepting them would silently skip migrations while GORM connects.
	invalid := []string{
		"allow",
		"prefer",
		"enabled",
		"true",
		"require; drop table users",
		"require&options=-c",
	}
	for _, raw := range invalid {
		if got, err := ParsePostgresSSLMode(raw); err == nil {
			t.Fatalf("ParsePostgresSSLMode(%q) = %q, want error", raw, got)
		}
	}
}

func TestBuildPostgresURLAcceptedByURLAndLibPQDriver(t *testing.T) {
	uStr := BuildPostgresURL(
		"pg_user",
		"p@ss!#%&/=? 密码",
		"::1",
		"5432",
		"WeKnora",
		"verify-full",
		"false",
	)
	parsed, err := url.Parse(uStr)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", uStr, err)
	}
	if parsed.Scheme != "postgres" || parsed.Host != "[::1]:5432" || parsed.Path != "/WeKnora" {
		t.Fatalf("unexpected parsed URL: %+v", parsed)
	}
	if pass, ok := parsed.User.Password(); !ok || pass != "p@ss!#%&/=? 密码" {
		t.Fatalf("password = %q (ok=%v), want exact UTF-8 roundtrip", pass, ok)
	}
	if got := parsed.Query().Get("sslmode"); got != "verify-full" {
		t.Fatalf("sslmode = %q, want verify-full", got)
	}
	if got := parsed.Query().Get("options"); got != "-c app.skip_embedding=false" {
		t.Fatalf("options = %q, want '-c app.skip_embedding=false'", got)
	}

	// Bare IPv6 with empty port must still produce a valid URL.
	bareIPv6 := BuildPostgresURL("u", "p", "::1", "", "app", "require", "")
	p2, err := url.Parse(bareIPv6)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", bareIPv6, err)
	}
	if p2.Host != "[::1]" || p2.Query().Has("options") {
		t.Fatalf("unexpected bare IPv6 URL: host=%q raw=%q", p2.Host, bareIPv6)
	}

	// Exercise the real lib/pq "postgres" driver (registered by golang-migrate's
	// postgres import in migration.go) against a local TCP listener that closes
	// immediately so lib/pq executes its sslmode validation path on every mode.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}

	for mode := range validPostgresSSLModes {
		dsn := BuildPostgresURL("postgres", "p@ss!#", host, port, "WeKnora", mode, "true")
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			t.Fatalf("sql.Open(postgres, mode=%s): %v", mode, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		pingErr := db.PingContext(ctx)
		cancel()
		_ = db.Close()
		if pingErr != nil && strings.Contains(pingErr.Error(), "unsupported sslmode") {
			t.Fatalf("lib/pq rejected sslmode=%q: %v", mode, pingErr)
		}
	}
}

func TestBuildPostgresGORMDSNParsedByPGX(t *testing.T) {
	cases := []struct {
		name     string
		host     string
		port     string
		user     string
		password string
		dbName   string
		sslMode  string
		wantPort uint16
	}{
		{
			name: "standard", host: "db.internal", port: "5432", user: "postgres",
			password: "secret", dbName: "WeKnora", sslMode: "require", wantPort: 5432,
		},
		{
			name: "empty_port_defaults_to_5432", host: "db.internal", port: "", user: "postgres",
			password: "", dbName: "WeKnora", sslMode: "disable", wantPort: 5432,
		},
		{
			name: "special_and_utf8_password", host: "db.internal", port: "15432", user: "pg_user",
			password: `a'b c\d 密码`, dbName: "WeKnora", sslMode: "verify-ca", wantPort: 15432,
		},
		{
			name: "verify_full", host: "::1", port: "5432", user: "postgres",
			password: "p", dbName: "WeKnora", sslMode: "verify-full", wantPort: 5432,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dsn := BuildPostgresGORMDSN(tc.host, tc.port, tc.user, tc.password, tc.dbName, tc.sslMode)
			cfg, err := pgconn.ParseConfig(dsn)
			if err != nil {
				t.Fatalf("pgconn.ParseConfig(%q): %v", dsn, err)
			}
			if cfg.Host != tc.host || cfg.Port != tc.wantPort ||
				cfg.User != tc.user || cfg.Password != tc.password ||
				cfg.Database != tc.dbName {
				t.Fatalf("parsed config mismatch: got %+v", cfg)
			}
		})
	}
}

func TestVerifyCATLSHandshakeParityBetweenPGXAndLibPQ(t *testing.T) {
	// Generate a private CA and a server cert issued ONLY for "cert-cn.internal"
	// (NOT matching the "localhost" alias clients connect to). Under verify-ca,
	// both pgx/v5 and lib/pq must validate the CA chain and complete TLS without
	// failing on hostname mismatch, loading ~/.postgresql/root.crt automatically.
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen CA key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "WeKnora Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	srvKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen server key: %v", err)
	}
	srvTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "cert-cn.internal"},
		DNSNames:     []string{"cert-cn.internal"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caCert, &srvKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create server cert: %v", err)
	}
	srvTLS := tls.Certificate{
		Certificate: [][]byte{srvDER, caDER},
		PrivateKey:  srvKey,
	}

	fakeHome := t.TempDir()
	pgDir := filepath.Join(fakeHome, ".postgresql")
	if err := os.MkdirAll(pgDir, 0o700); err != nil {
		t.Fatalf("mkdir .postgresql: %v", err)
	}
	rootCertPath := filepath.Join(pgDir, "root.crt")
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	if err := os.WriteFile(rootCertPath, caPEM, 0o600); err != nil {
		t.Fatalf("write root.crt: %v", err)
	}
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("PGSSLROOTCERT", "")
	t.Setenv("PGSSLSNI", "")

	// Fake PostgreSQL listener: accept SSLRequest (80877103), reply 'S',
	// complete the TLS handshake, then close cleanly so drivers fail only on
	// post-TLS startup EOF (never on TLS/x509 verification).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	handshakeDone := make(chan error, 4)
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				var req [8]byte
				if _, err := io.ReadFull(c, req[:]); err != nil {
					handshakeDone <- err
					return
				}
				if binary.BigEndian.Uint32(req[4:8]) != 80877103 {
					return
				}
				if _, err := c.Write([]byte{'S'}); err != nil {
					handshakeDone <- err
					return
				}
				tlsConn := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{srvTLS}})
				handshakeDone <- tlsConn.Handshake()
			}(raw)
		}
	}()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}

	// 1. GORM / pgx/v5 verify-ca via "localhost" (not in cert SAN).
	pgxDSN := BuildPostgresGORMDSN("localhost", port, "postgres", "secret", "WeKnora", "verify-ca")
	pgxCfg, err := pgconn.ParseConfig(pgxDSN)
	if err != nil {
		t.Fatalf("pgconn.ParseConfig: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, pgxErr := pgconn.ConnectConfig(ctx, pgxCfg)
	cancel()
	if pgxErr != nil && strings.Contains(pgxErr.Error(), "x509:") {
		t.Fatalf("pgx/v5 verify-ca failed TLS verification: %v", pgxErr)
	}
	if err := <-handshakeDone; err != nil {
		t.Fatalf("server TLS handshake with pgx/v5 failed: %v", err)
	}

	// 2. golang-migrate / lib/pq verify-ca via "localhost" (not in cert SAN).
	pqURL := BuildPostgresURL("postgres", "secret", "localhost", port, "WeKnora", "verify-ca", "true")
	db, err := sql.Open("postgres", pqURL)
	if err != nil {
		t.Fatalf("sql.Open(postgres): %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	pqErr := db.PingContext(ctx2)
	cancel2()
	_ = db.Close()
	if pqErr != nil && strings.Contains(pqErr.Error(), "x509:") {
		t.Fatalf("lib/pq verify-ca failed TLS verification (url=%q): %v", pqURL, pqErr)
	}
	if err := <-handshakeDone; err != nil {
		t.Fatalf("server TLS handshake with lib/pq failed: %v", err)
	}
}
