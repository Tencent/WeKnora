package core

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConnectorErrorOperationReasonsAreSafe(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&APIError{Category: ErrorCategoryTransient, Operation: "export_poll_budget_exhausted"}, "feishu_export_timeout"},
		{&APIError{Category: ErrorCategoryTransient, Operation: "create_export_task", Cause: context.DeadlineExceeded}, "feishu_export_timeout"},
		{&APIError{Category: ErrorCategoryPermission, Operation: "create_export_task"}, "feishu_export_forbidden"},
		{&APIError{Category: ErrorCategoryPermission, Operation: "download_export_file"}, "feishu_download_forbidden"},
		{&APIError{Category: ErrorCategoryAppScope, Operation: "create_export_task"}, "feishu_auth_or_permission"},
		{&APIError{Category: ErrorCategoryRateLimit, Operation: "create_export_task"}, "feishu_rate_limited"},
		{&APIError{Category: ErrorCategoryTransient, Operation: "download_drive_file", Cause: context.DeadlineExceeded}, "feishu_timeout"},
		{ErrResponseTooLarge, "feishu_file_too_large"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			code, _, fallback := feishuFailure(fmt.Errorf("private token ticket http://internal:9999?secret=123: %w", tc.err))
			require.Equal(t, tc.want, code)
			for _, secret := range []string{"private", "ticket", "internal", "secret=123"} {
				require.NotContains(t, fallback, secret)
			}
		})
	}
}
