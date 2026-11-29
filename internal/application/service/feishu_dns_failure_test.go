package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestFeishuReparseDNSVerificationFailure(t *testing.T) {
	t.Setenv("FEISHU_SAFE_INCREMENTAL_ENABLED", "true")
	ds := &types.DataSource{Type: "feishu_drive"}
	item := &types.FetchedItem{ExternalID: "synthetic-document"}
	dns := fmt.Errorf("synthetic preflight: %w", errors.Join(
		utils.ErrSSRFRequestRejected, utils.ErrSSRFDNSVerificationUnavailable))
	code, permanent := classifySourceReparseProcessingFailure(ds, item, dns)
	require.Equal(t, "source_dns_verification_unavailable", code)
	require.False(t, permanent)
	require.Empty(t, feishuDocumentFailureCode(ds, item, dns), "regular sync isolation is unchanged")
	for _, err := range []error{
		errors.New("SSRF DNS resolution failed"),
		utils.ErrSSRFRequestRejected,
		fmt.Errorf("restricted address: %w", utils.ErrSSRFRequestRejected),
	} {
		code, permanent := classifySourceReparseProcessingFailure(ds, item, err)
		require.Equal(t, "source_address_blocked", code)
		require.True(t, permanent)
	}
	for _, fence := range []error{feishusafety.ErrClosed, types.ErrStaleSyncExecution} {
		joined := errors.Join(fence, dns)
		code, _ := classifySourceReparseProcessingFailure(ds, item, joined)
		require.NotEqual(t, "source_dns_verification_unavailable", code)
		require.ErrorIs(t, joined, fence)
	}
}
