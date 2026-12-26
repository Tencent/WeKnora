package modelgov

import (
	"errors"
	"fmt"
	"testing"
)

func TestClassifyUserError(t *testing.T) {
	code, msg, ok := ClassifyUserError(fmt.Errorf("embed: %w", ErrBudget))
	if !ok || code != ErrorCodeBudgetExceeded || msg == "" {
		t.Fatalf("got (%q, %q, %v), want budget error", code, msg, ok)
	}

	code, msg, ok = ClassifyUserError(fmt.Errorf("embed: %w", ErrUnpriced))
	if !ok || code != ErrorCodeUnpriced || msg == "" {
		t.Fatalf("got (%q, %q, %v), want unpriced error", code, msg, ok)
	}

	if code, msg, ok := ClassifyUserError(errors.New("timeout")); ok || code != "" || msg != "" {
		t.Fatalf("got (%q, %q, %v), want unclassified", code, msg, ok)
	}
}

