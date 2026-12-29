package retriever

import (
	"fmt"
	"net/http"
	"testing"

	ollamaapi "github.com/ollama/ollama/api"

	"github.com/Tencent/WeKnora/internal/models/api"
)

func TestIsServiceWidePermanentEmbeddingError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"401 unauthorized", wrappedPermanent(http.StatusUnauthorized), true},
		{"403 forbidden", wrappedPermanent(http.StatusForbidden), true},
		{"404 missing model", wrappedPermanent(http.StatusNotFound), true},
		{"410 retired model", wrappedPermanent(http.StatusGone), true},
		{"400 bad request", wrappedPermanent(http.StatusBadRequest), false},
		{"422 unprocessable", wrappedPermanent(http.StatusUnprocessableEntity), false},
		{"408 timeout", wrappedPermanent(http.StatusRequestTimeout), false},
		{"429 rate limited", wrappedPermanent(http.StatusTooManyRequests), false},
		{"503 unavailable", wrappedPermanent(http.StatusServiceUnavailable), false},
		{
			"ollama authorization",
			fmt.Errorf("ollama: %w", ollamaapi.AuthorizationError{
				StatusCode: http.StatusUnauthorized,
				Status:     "401 Unauthorized",
			}),
			true,
		},
		{
			"ollama bad request",
			fmt.Errorf("ollama: %w", ollamaapi.StatusError{
				StatusCode:   http.StatusBadRequest,
				ErrorMessage: "bad input",
			}),
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsServiceWidePermanentEmbeddingError(tc.err); got != tc.want {
				t.Fatalf("IsServiceWidePermanentEmbeddingError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func wrappedPermanent(status int) error {
	return fmt.Errorf("%w: %w", ErrPermanentEmbedding, &api.HTTPError{StatusCode: status})
}
