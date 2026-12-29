package container

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenDuckDBStopsWaitingForStalledExtensionDownload(t *testing.T) {
	t.Setenv("DUCKDB_SKIP_EXTENSION_LOAD", "")
	attempted := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	repo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(attempted) })
		<-release
		http.NotFound(w, r)
	}))
	defer func() {
		close(release)
		repo.Close()
	}()

	start := time.Now()
	db, err := openDuckDB(duckDBTestDSN(t, repo.URL), 500*time.Millisecond)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.Less(t, time.Since(start), 10*time.Second)

	select {
	case <-attempted:
	case <-time.After(5 * time.Second):
		t.Fatal("extension install was not attempted")
	}
	var one int
	require.NoError(t, db.QueryRow("SELECT 1").Scan(&one))
	require.Equal(t, 1, one)
}

func TestOpenDuckDBReturnsOnceExtensionSetupFinishes(t *testing.T) {
	t.Setenv("DUCKDB_SKIP_EXTENSION_LOAD", "")
	var mu sync.Mutex
	var requested []string
	repo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()
		http.NotFound(w, r)
	}))
	t.Cleanup(repo.Close)

	start := time.Now()
	db, err := openDuckDB(duckDBTestDSN(t, repo.URL), time.Minute)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.Less(t, time.Since(start), 30*time.Second)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, requested, 2, "both installs should finish before startup continues")
	require.Contains(t, requested[0], "excel.duckdb_extension")
	require.Contains(t, requested[1], "spatial.duckdb_extension")
}

func TestOpenDuckDBSkipsExtensionSetupWhenDisabled(t *testing.T) {
	for _, value := range []string{"1", "TrUe"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("DUCKDB_SKIP_EXTENSION_LOAD", value)
			attempted := make(chan struct{}, 2)
			repo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempted <- struct{}{}
				http.NotFound(w, r)
			}))
			t.Cleanup(repo.Close)
			db, err := openDuckDB(duckDBTestDSN(t, repo.URL), time.Minute)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			require.NoError(t, db.Ping())
			select {
			case <-attempted:
				t.Fatal("disabled setup contacted the extension repository")
			default:
			}
		})
	}
}

func duckDBTestDSN(t *testing.T, repository string) string {
	t.Helper()
	return fmt.Sprintf(":memory:?custom_extension_repository=%s&extension_directory=%s", repository, t.TempDir())
}
