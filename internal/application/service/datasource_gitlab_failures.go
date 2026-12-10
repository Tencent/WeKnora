package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/application/access"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

type gitLabFailureRepository interface {
	RecordGitLabItemFailure(context.Context, *types.DataSource, *types.GitLabItemFailure) error
	ListGitLabItemFailures(context.Context, *types.DataSource) ([]types.GitLabItemFailure, error)
	ResolveGitLabItemFailure(context.Context, *types.DataSource, string, string) error
}

type sourceAdmissionStageError struct {
	stage string
	cause error
}

func (e *sourceAdmissionStageError) Error() string { return "source admission failed at " + e.stage }
func (e *sourceAdmissionStageError) Unwrap() error { return e.cause }

func sourceAdmissionFailure(stage string, cause error) error {
	return &sourceAdmissionStageError{stage: stage, cause: cause}
}

func syncItemFailure(err error) (string, string) {
	var app *werrors.AppError
	var quota *types.StorageQuotaExceededError
	switch {
	case errors.Is(err, types.ErrOrdinaryCandidatePending):
		return "source_version_pending", "上一版本仍在处理；新版本已保留，将自动重试，原文档和任务不会被删除"
	case errors.Is(err, ErrInvalidFileType):
		return "unsupported_file_type", "文件类型不受支持，请转换为支持的格式后重试"
	case errors.Is(err, ErrInvalidURL):
		return "invalid_url", "文档 URL 无效，请修正来源地址后重试"
	case errors.Is(err, docparser.ErrEmptyJSONContent), errors.Is(err, docparser.ErrInvalidJSONContent):
		return "invalid_json_content", "JSON 内容为空或格式无效，请修正源文件后重试"
	case errors.As(err, &quota):
		return "storage_quota_exceeded", "存储配额不足，请释放空间或调整配额后重试"
	case errors.As(err, &app):
		switch app.Code {
		case werrors.ErrImportPrerequisiteMissing:
			return "prerequisite_not_configured", "请配置知识库的 VLM 图片模型或 ASR 语音模型后重试"
		case werrors.ErrValidation:
			return "invalid_item_name", "文件名或路径包含非法字符，请修正后重试"
		}
	}
	return "ingest_failed", "文件接纳失败；进度及失败项已保留，将有界重试；请检查存储、数据库和任务服务"
}

func isEmptyGitLabFile(ds *types.DataSource, item *types.FetchedItem) bool {
	return ds != nil && ds.Type == types.ConnectorTypeGitLab && item.FileName != "" &&
		item.Metadata["gitlab_commit_sha"] != "" &&
		item.Metadata["error"] == "" && len(item.Content) == 0 && item.URL == "" &&
		!item.IsDeleted
}

func gitLabGlobalIngestFailure(err error) bool {
	var app *werrors.AppError
	var quota *types.StorageQuotaExceededError
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, types.ErrStaleSyncExecution) || errors.Is(err, access.ErrForbidden) ||
		errors.Is(err, types.ErrLegacySourceRestricted) || errors.As(err, &quota) ||
		(errors.As(err, &app) && (app.Code == werrors.ErrForbidden || app.Code == werrors.ErrUnauthorized))
}

func (h *streamSyncHandler) retainGitLabFailure(ctx context.Context, item types.FetchedItem, cause error) error {
	repo, ok := h.svc.dsRepo.(gitLabFailureRepository)
	if !ok {
		return errors.New("durable GitLab failure repository unavailable")
	}
	code, message := syncItemFailure(cause)
	for i := len(h.result.Errors) - 1; i >= 0; i-- {
		existing := h.result.Errors[i]
		if existing.Title == item.Title && existing.Code == "office_encrypted" {
			code, message = existing.Code, existing.Message
			break
		}
	}
	if v := item.Metadata["gitlab_error_code"]; v != "" {
		code = v
		message = "GitLab 文件获取失败；已保留失败项，请检查源文件及连接后重试"
	}
	configHash := sha256.Sum256(h.ds.Config)
	f := &types.GitLabItemFailure{
		ExternalID: item.ExternalID, ProjectID: item.Metadata["gitlab_project_id"],
		Ref: item.Metadata["gitlab_ref"], CommitSHA: item.Metadata["gitlab_commit_sha"],
		Path: item.Metadata["gitlab_path"], ContentSHA256: item.Metadata["gitlab_content_sha256"],
		ConfigurationHash: hex.EncodeToString(configHash[:]), ErrorCode: code,
	}
	if err := repo.RecordGitLabItemFailure(ctx, h.ds, f); err != nil {
		return errors.Join(cause, err)
	}
	h.result.DurableItemFailures++
	for i := len(h.result.Errors) - 1; i >= 0; i-- {
		if h.result.Errors[i].Title == item.Title {
			h.result.Errors[i].Code = code
			h.result.Errors[i].Message = message
			break
		}
	}
	// Only metadata is emitted. In particular cause.Error(), config and body are excluded.
	e, _ := types.SyncExecutionFromContext(ctx)
	stage := "item_admission"
	var admission *sourceAdmissionStageError
	if errors.As(cause, &admission) {
		stage = admission.stage
	}
	var sqlState interface{ SQLState() string }
	state := ""
	if errors.As(cause, &sqlState) {
		state = sqlState.SQLState()
	}
	event := map[string]any{
		"datasource_id": h.ds.ID, "sync_log_id": e.SyncLogID, "execution_generation": e.Generation,
		"project_id": f.ProjectID, "commit_sha": f.CommitSHA, "external_id": f.ExternalID,
		"file_type":     getFileType(item.FileName),
		"failure_stage": stage, "error_code": code, "error_type": fmt.Sprintf("%T", cause), "sql_state": state,
		"retryable":   code == "ingest_failed" || code == "source_version_pending",
		"retry_count": f.RetryCount, "next_retry_at": f.NextRetryAt, "checkpoint_state": "durable_retry_receipt",
		"admission_state": "not_accepted", "compensation_committed": true,
	}
	raw, _ := json.Marshal(event)
	logger.Warnf(ctx, "datasource_item_failure %s", raw)
	return nil
}

func (h *streamSyncHandler) PendingGitLabFiles(
	ctx context.Context,
	project, ref string,
) ([]types.GitLabItemFailure, error) {
	repo, ok := h.svc.dsRepo.(gitLabFailureRepository)
	if !ok {
		return nil, errors.New("durable GitLab failure repository unavailable")
	}
	all, err := repo.ListGitLabItemFailures(ctx, h.ds)
	if err != nil {
		return nil, err
	}
	var out []types.GitLabItemFailure
	for _, f := range all {
		if f.ProjectID == project && f.Ref == ref && !h.observations["gitlab_seen:"+f.ExternalID] {
			out = append(out, f)
		}
	}
	return out, nil
}
