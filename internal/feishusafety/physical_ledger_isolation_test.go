package feishusafety

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
)

func TestPhysicalLedgerAdmissionFailureDoesNotTripIndependentSources(t *testing.T) {
	for _, phase := range []string{"headers", "response"} {
		t.Run(phase, func(t *testing.T) {
			guard, client := fixture(t, Config{})
			tripRequestFailure(context.Background(), guard, physicalcall.ErrLedgerUnavailable, false, phase)
			if err := guard.Check(context.Background()); err != nil {
				t.Fatal("local audit failure closed source authority", err)
			}
			if client.Get(context.Background(), guard.key("trip")).Val() != "" {
				t.Fatal("local audit failure tripped global source gate")
			}
		})
	}
}

func TestPhysicalLedgerWrappedOrUnknownFailureRetainsClosedPolicy(t *testing.T) {
	guard, client := fixture(t, Config{})
	tripRequestFailure(
		context.Background(),
		guard,
		fmt.Errorf(
			"synthetic unrelated failure: %w",
			physicalcall.ErrLedgerUnavailable,
		),
		false,
		"response",
	)
	if client.Get(
		context.Background(),
		guard.key("trip"),
	).Val() != "feishu_response_io_failure" || guard.Check(context.Background()) == nil {
		t.Fatal("non-sentinel failure bypassed closed policy")
	}
}
