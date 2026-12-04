package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/feishudocx"
	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser/anydoc"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestFeishuDocumentFailureClassification(t *testing.T) {
	t.Setenv("FEISHU_SAFE_INCREMENTAL_ENABLED", "true")
	ds := &types.DataSource{Type: "feishu_drive"}
	item := &types.FetchedItem{ExternalID: "doc"}
	for _, tc := range []struct {
		err  error
		code string
	}{
		{&repository.LegacyFenceError{Reason: "source_revision_content_conflict"}, "source_revision_content_conflict"},
		{&repository.LegacyFenceError{Reason: "latest_source_snapshot_changed"}, ""},
		{
			&repository.LegacyFenceError{Reason: "latest_source_baseline_expired"},
			"source_verification_unavailable",
		},
		{&repository.LegacyFenceError{Reason: "latest_source_baseline_changed"}, ""},
		{errors.New("latest_source_baseline_expired"), ""},
		{
			errors.Join(
				&repository.LegacyFenceError{Reason: "latest_source_baseline_expired"},
				feishusafety.ErrClosed,
			),
			"",
		},
		{
			errors.Join(
				&repository.LegacyFenceError{Reason: "latest_source_baseline_expired"},
				types.ErrStaleSyncExecution,
			),
			"",
		},
		{errors.New("latest_source_snapshot_changed"), ""},
		{
			&feishuStagingRefusal{reason: "versioned_image_staging_required"},
			"safe_staging_versioned_image_staging_required",
		},
		{&repository.LegacyFenceError{Reason: "source_revision_regressed"}, ""},
		{&repository.LegacyFenceError{Reason: "cross_version_parent"}, ""},
		{&feishuStagingRefusal{reason: "parser_result_unavailable"}, ""},
		{feishusafety.ErrBudgetBusy, "embedding_budget_busy"},
		{feishusafety.ErrSourceValidationUnavailable, "source_verification_unavailable"},
		{fmt.Errorf("probe: %w", feishusafety.ErrSourceValidationUnavailable), "source_verification_unavailable"},
		{feishusafety.ErrClosed, ""},
		{
			&feishusafety.ProviderResponseError{Status: 403, Cause: errors.New("provider denied")},
			"embedding_provider_http_403",
		},
		{feishusafety.ErrProviderFailure, "embedding_provider_failed"},
		{errors.Join(feishusafety.ErrProviderFailure, feishusafety.ErrClosed), ""},
		{errors.Join(feishusafety.ErrProviderFailure, types.ErrStaleSyncExecution), ""},
		{errors.New(feishusafety.ErrProviderFailure.Error()), ""},
		{types.ErrStaleSyncExecution, ""},
		{feishudocx.ErrInvalidXLSXPackage, "safe_staging_invalid_xlsx_package"},
		{fmt.Errorf("source package: %w", feishudocx.ErrInvalidXLSXPackage), "safe_staging_invalid_xlsx_package"},
		{errors.New(feishudocx.ErrInvalidXLSXPackage.Error()), ""},
		{anydoc.ErrResourceLimit, "safe_staging_parser_resource_limit"},
		{fmt.Errorf("native converter: %w", anydoc.ErrResourceLimit), "safe_staging_parser_resource_limit"},
		{errors.New(anydoc.ErrResourceLimit.Error()), ""},
		{anydoc.ErrUnavailable, ""},
		{&feishuStagingRefusal{reason: "parser_timeout"}, "safe_staging_parser_timeout"},
		{&feishuStagingRefusal{reason: "parser_busy"}, "safe_staging_parser_busy"},
		{errors.New((&feishuStagingRefusal{reason: "parser_timeout"}).Error()), ""},
		{errors.New((&feishuStagingRefusal{reason: "parser_busy"}).Error()), ""},
		{ErrFeishuStagingRequired, ""},
		{context.Canceled, ""},
		{errors.New("unknown"), ""},
		{ErrInvalidFileType, "unsupported_file_type"},
		{fmt.Errorf("wrapped: %w", ErrInvalidFileType), "unsupported_file_type"},
	} {
		require.Equal(t, tc.code, feishuDocumentFailureCode(ds, item, tc.err))
	}
	item.IsDeleted = true
	require.Empty(t, feishuDocumentFailureCode(ds, item,
		&repository.LegacyFenceError{Reason: "source_revision_content_conflict"}))
}

func TestFeishuDocumentFailureWithUnchangedDocumentsIsPartial(t *testing.T) {
	result := &types.SyncResult{Total: 1, Failed: 1, Unchanged: 2}
	require.NoError(t, allFetchedItemsFailedError(result))
	status, _ := streamingSyncOutcome(result)
	require.Equal(t, types.SyncLogStatusPartial, status)
	result.Unchanged = 0
	require.Error(t, allFetchedItemsFailedError(result))
}

func TestFeishuDocumentFailureEmptyReaderResultDoesNotMaskUnknownFailures(t *testing.T) {
	t.Setenv("FEISHU_SAFE_INCREMENTAL_ENABLED", "true")
	ds := &types.DataSource{Type: "feishu"}
	item := &types.FetchedItem{ExternalID: "empty-workbook", SourceResourceID: "root"}
	metadata := map[string]string{
		"parser_failure_protocol": "v1", "parser_failure_code": "empty_parsed_content",
	}
	result := &types.ReadResult{Error: "Failed to parse: private/source.xlsx", Metadata: metadata}
	err := feishuDocumentParserRefusal(result, "xlsx")
	require.Equal(t, "safe_staging_empty_parsed_content", feishuDocumentFailureCode(ds, item, err))
	require.NotContains(t, err.Error(), "private/")
	for _, unknown := range []*types.ReadResult{
		nil,
		{Error: result.Error},
		{Error: result.Error, Metadata: map[string]string{"parser_failure_code": "empty_parsed_content"}},
		{Error: result.Error, Metadata: metadata, MarkdownContent: "must not be discarded"},
		{Error: result.Error, Metadata: metadata, ImageRefs: []types.ImageRef{{Filename: "image.png"}}},
	} {
		require.Empty(t, feishuDocumentFailureCode(ds, item, feishuDocumentParserRefusal(unknown, "xlsx")))
	}
}

func TestFeishuDocumentFailureParserRowLimit(t *testing.T) {
	t.Setenv("FEISHU_SAFE_INCREMENTAL_ENABLED", "true")
	ds := &types.DataSource{Type: "feishu"}
	item := &types.FetchedItem{ExternalID: "oversized-row", SourceResourceID: "root"}
	const detail = "sheet='synthetic', row=40, size=7888, hard_max_chars=7500)"
	for _, prefix := range []string{
		"parser semantic chunk too large; set xlsx_context_column_count to enable cell-level splitting (",
		"parser semantic chunk too large; xlsx_context_column_count must leave at least one payload column (",
	} {
		for _, kind := range []string{"xls", "xlsx", "xlsm"} {
			err := feishuDocumentParserRefusal(&types.ReadResult{Error: prefix + detail}, kind)
			require.Error(t, err)
			require.Equal(t, "safe_staging_parser_semantic_row_too_large", feishuDocumentFailureCode(ds, item, err))
		}
	}
	for _, result := range []*types.ReadResult{
		nil,
		{Error: "backend unavailable"},
		{Error: "PermissionError"},
		{Error: "parser semantic chunk too large; unrecognized error"},
		{Error: "parser semantic chunk too large; set xlsx_context_column_count to enable cell-level splitting ("},
	} {
		err := feishuDocumentParserRefusal(result, "xls")
		require.Error(t, err)
		require.Empty(t, feishuDocumentFailureCode(ds, item, err), "unknown parser faults still abort")
	}
	require.NoError(t, feishuDocumentParserRefusal(&types.ReadResult{MarkdownContent: "complete content"}, "xls"))
	require.Empty(t, feishuDocumentFailureCode(ds, item, feishuDocumentParserRefusal(
		&types.ReadResult{Error: "parser semantic chunk too large; set " +
			"xlsx_context_column_count to enable cell-level splitting (" + detail}, "docx")))
}

func TestFeishuDocumentFetchFailureClassification(t *testing.T) {
	t.Setenv("FEISHU_SAFE_INCREMENTAL_ENABLED", "true")
	ds := &types.DataSource{Type: "feishu_drive"}
	item := &types.FetchedItem{ExternalID: "doc", SourceResourceID: "root", Metadata: map[string]string{
		"failure_stage": "fetch_document", "feishu_error_category": "transient",
	}}
	require.Equal(t, "feishu_document_fetch_transient", feishuDocumentFetchFailureCode(ds, item))
	item.Metadata["feishu_error_category"] = "rate_limit"
	require.Equal(t, "feishu_document_fetch_rate_limited", feishuDocumentFetchFailureCode(ds, item))
	for category, code := range map[string]string{
		"permission": "feishu_document_permission_denied", "not_found": "feishu_document_not_found",
	} {
		item.Metadata["feishu_error_category"] = category
		require.Equal(t, code, feishuDocumentFetchFailureCode(ds, item))
	}
	for _, category := range []string{"auth", "unclassified", "permanent"} {
		item.Metadata["feishu_error_category"] = category
		require.Empty(t, feishuDocumentFetchFailureCode(ds, item))
	}
	item.Metadata["feishu_error_category"] = "transient"
	item.Metadata["failure_stage"] = "list_children"
	require.Empty(t, feishuDocumentFetchFailureCode(ds, item), "partial listings stay fatal")
	item.Metadata["failure_stage"] = "fetch_document"
	item.IsDeleted = true
	require.Empty(t, feishuDocumentFetchFailureCode(ds, item))
}

func TestFeishuDocumentFailureUnlistedIsNotSuccess(t *testing.T) {
	h := &streamSyncHandler{result: &types.SyncResult{Unchanged: 1}}
	h.ObserveDocument("root", "unlisted-doc", "pending_unlisted")
	h.ObserveDocument("overlapping-root", "unlisted-doc", "pending_unlisted")
	require.Equal(t, 1, h.result.Failed)
	require.Equal(t, "feishu_document_pending_unlisted", h.result.Errors[0].Code)
	status, _ := streamingSyncOutcome(h.result)
	require.Equal(t, types.SyncLogStatusPartial, status)
}

func TestDocumentRetryExhaustionRemainsPartial(t *testing.T) {
	h := &streamSyncHandler{result: &types.SyncResult{Unchanged: 2}}
	h.ObserveDocument("root", "A", "retry_exhausted")
	h.ObserveDocument("overlap", "A", "retry_exhausted")
	require.Equal(t, 1, h.result.Failed)
	require.Equal(t, "feishu_document_retry_exhausted", h.result.Errors[0].Code)
	status, _ := streamingSyncOutcome(h.result)
	require.Equal(t, types.SyncLogStatusPartial, status)
}
