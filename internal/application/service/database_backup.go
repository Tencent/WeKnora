package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"gorm.io/gorm"
)

// Database backup orchestration.
//
// The actual pg_dump / pg_restore runs on the host release-agent, because:
//   - the app image ships a PostgreSQL 15 client while the server is 17, and
//     pg_dump refuses to dump a newer server;
//   - a restore must stop the app container before swapping databases, which
//     only the host-side agent can do.
//
// This service owns the schedule, the history rows, retention and the
// user-facing API surface. The agent stays stateless apart from its last
// backup/restore result.

var errBackupBusy = errors.New("已有备份或回滚任务在执行，请稍后再试")

// backupFilenameRe matches the names the agent is allowed to create. The
// pre-release dump uses weknora-pre-<sha7>-<yyyyMMdd-HHmmss>.dump, so a dated
// suffix stays compatible.
var backupFilenameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.dump$`)

const (
	backupKeyEnabled       = "backup.enabled"
	backupKeyScheduleMode  = "backup.schedule_mode"
	backupKeyIntervalHours = "backup.interval_hours"
	backupKeyDailyTime     = "backup.daily_time"
	backupKeyMaxKeep       = "backup.max_keep"
	backupKeyTarget        = "backup.target"
	backupKeyBackendID     = "backup.minio_backend_id"

	backupEnvEnabled       = "WEKNORA_BACKUP_ENABLED"
	backupEnvScheduleMode  = "WEKNORA_BACKUP_SCHEDULE_MODE"
	backupEnvIntervalHours = "WEKNORA_BACKUP_INTERVAL_HOURS"
	backupEnvDailyTime     = "WEKNORA_BACKUP_DAILY_TIME"
	backupEnvMaxKeep       = "WEKNORA_BACKUP_MAX_KEEP"
	backupEnvTarget        = "WEKNORA_BACKUP_TARGET"
	backupEnvBackendID     = "WEKNORA_BACKUP_MINIO_BACKEND_ID"

	// backupObjectPrefix segregates dumps from normal knowledge-base objects
	// inside the shared bucket.
	backupObjectPrefix = "db-backups/"
)

type DatabaseBackupService struct {
	repo     *repository.DatabaseBackupRepository
	settings interfaces.SystemSettingService
	db       *gorm.DB

	baseURL string
	token   string
	http    *http.Client
	// transfer has no global timeout: moving a 600MB+ dump needs tens of
	// seconds. Deadlines come from the caller's context.
	transfer *http.Client

	runMu sync.Mutex
}

func NewDatabaseBackupService(
	repo *repository.DatabaseBackupRepository,
	settings interfaces.SystemSettingService,
	db *gorm.DB,
) *DatabaseBackupService {
	return &DatabaseBackupService{
		repo:     repo,
		settings: settings,
		db:       db,
		baseURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("RELEASE_AGENT_URL")), "/"),
		token:    strings.TrimSpace(os.Getenv("RELEASE_AGENT_TOKEN")),
		http:     &http.Client{Timeout: 15 * time.Second},
		transfer: &http.Client{},
	}
}

// ---------- agent wire types ----------

type agentBackupFile struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   string `json:"mod_time"`
}

type agentBackupState struct {
	Busy        bool                      `json:"busy"`
	Stage       string                    `json:"stage"`
	BackupDir   string                    `json:"backup_dir"`
	Backups     []agentBackupFile         `json:"backups"`
	LastBackup  *types.AgentBackupResult  `json:"last_backup"`
	LastRestore *types.AgentRestoreResult `json:"last_restore"`
	At          string                    `json:"at"`
}

func (s *DatabaseBackupService) available() bool {
	return s.baseURL != "" && s.token != ""
}

func (s *DatabaseBackupService) unavailableErr() error {
	return errors.New("未配置 RELEASE_AGENT_URL / RELEASE_AGENT_TOKEN，数据库备份功能不可用")
}

func (s *DatabaseBackupService) callAgent(
	ctx context.Context,
	method, path string,
	body any,
	out any,
) error {
	if !s.available() {
		return s.unavailableErr()
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("X-Release-Token", s.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接数据库备份服务（release-agent 未启动？）: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("备份服务返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("解析备份服务响应失败: %w", err)
		}
	}
	return nil
}

func (s *DatabaseBackupService) agentState(ctx context.Context) (*agentBackupState, error) {
	var st agentBackupState
	if err := s.callAgent(ctx, http.MethodGet, "/db/backups", nil, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// ---------- config ----------

// LoadConfig resolves the backup.* system settings, clamping every value so a
// hand-edited DB row cannot schedule a backup every second or keep 10k files.
func (s *DatabaseBackupService) LoadConfig(ctx context.Context) types.BackupConfig {
	cfg := types.BackupConfig{
		Enabled:       s.settings.GetBool(ctx, backupKeyEnabled, backupEnvEnabled, false),
		Mode:          s.settings.GetString(ctx, backupKeyScheduleMode, backupEnvScheduleMode, "daily"),
		IntervalHours: s.settings.GetInt(ctx, backupKeyIntervalHours, backupEnvIntervalHours, 24),
		DailyTime:     s.settings.GetString(ctx, backupKeyDailyTime, backupEnvDailyTime, "02:00"),
		MaxKeep:       s.settings.GetInt(ctx, backupKeyMaxKeep, backupEnvMaxKeep, 7),
		Target:        s.settings.GetString(ctx, backupKeyTarget, backupEnvTarget, types.BackupTargetLocal),
		BackendID:     strings.TrimSpace(s.settings.GetString(ctx, backupKeyBackendID, backupEnvBackendID, "")),
	}
	if cfg.Mode != "interval" && cfg.Mode != "daily" {
		cfg.Mode = "daily"
	}
	if cfg.Target != types.BackupTargetLocal && cfg.Target != types.BackupTargetMinIO {
		cfg.Target = types.BackupTargetLocal
	}
	if cfg.IntervalHours < 1 {
		cfg.IntervalHours = 1
	}
	if cfg.IntervalHours > 8760 {
		cfg.IntervalHours = 8760
	}
	if cfg.MaxKeep < 1 {
		cfg.MaxKeep = 1
	}
	if cfg.MaxKeep > 365 {
		cfg.MaxKeep = 365
	}
	if _, _, err := parseDailyTime(cfg.DailyTime); err != nil {
		cfg.DailyTime = "02:00"
	}
	return cfg
}

func parseDailyTime(v string) (hour, minute int, err error) {
	parts := strings.Split(strings.TrimSpace(v), ":")
	if len(parts) != 2 {
		return 0, 0, errors.New("时间格式应为 HH:MM")
	}
	hour, err = strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, err
	}
	minute, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, err
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, errors.New("时间超出范围")
	}
	return hour, minute, nil
}

// ---------- queries ----------

func (s *DatabaseBackupService) Overview(ctx context.Context) *types.DatabaseBackupsResponse {
	resp := &types.DatabaseBackupsResponse{
		Files: []types.DatabaseBackupFile{},
		Runs:  []*types.DatabaseBackupRun{},
	}
	runs, err := s.repo.List(ctx, 50)
	if err != nil {
		logger.Warnf(ctx, "[database_backup] list runs failed: %v", err)
	} else if runs != nil {
		resp.Runs = runs
	}

	cfg := s.LoadConfig(ctx)
	resp.Storage = types.BackupStorageInfo{Target: cfg.Target, Provider: cfg.Target, Available: true}

	var agentFiles []agentBackupFile
	st, err := s.agentState(ctx)
	if err != nil {
		// The agent being down must not hide MinIO objects: listing them only
		// needs the object store.
		resp.AgentAvailable = false
		resp.AgentError = err.Error()
	} else {
		resp.AgentAvailable = true
		resp.Busy = st.Busy
		resp.Stage = st.Stage
		resp.LastBackup = st.LastBackup
		resp.LastRestore = st.LastRestore
		agentFiles = st.Backups
	}

	files := make([]types.DatabaseBackupFile, 0, len(agentFiles))
	if cfg.Target == types.BackupTargetMinIO {
		store, storeErr := s.minioStore(ctx, cfg)
		if storeErr != nil {
			resp.Storage.Available = false
			resp.Storage.Error = storeErr.Error()
		} else {
			resp.Storage.Provider = "minio"
			resp.Storage.BackendName = store.backendName
			resp.Storage.Bucket = store.bucket
			resp.Storage.Endpoint = store.endpoint
			minioFiles, listErr := s.listMinioBackups(ctx, store)
			if listErr != nil {
				resp.Storage.Available = false
				resp.Storage.Error = listErr.Error()
			} else {
				files = append(files, minioFiles...)
			}
		}
		// Host copies are usually deleted after a successful upload, but a
		// failed upload leaves one behind; keep it visible so it can be
		// deleted or retried manually.
		seen := make(map[string]struct{}, len(files))
		for _, f := range files {
			seen[f.Name] = struct{}{}
		}
		for _, f := range agentFiles {
			if _, ok := seen[f.Name]; ok {
				continue
			}
			files = append(files, types.DatabaseBackupFile{
				Name:      f.Name,
				SizeBytes: f.SizeBytes,
				CreatedAt: f.ModTime,
				Storage:   types.BackupStorageLocal,
			})
		}
	} else {
		resp.Storage.Provider = "local"
		for _, f := range agentFiles {
			files = append(files, types.DatabaseBackupFile{
				Name:      f.Name,
				SizeBytes: f.SizeBytes,
				CreatedAt: f.ModTime,
				Storage:   types.BackupStorageLocal,
			})
		}
	}
	if files == nil {
		files = []types.DatabaseBackupFile{}
	}

	// Join run metadata onto the file list so the UI can show who triggered
	// each dump without a second lookup table.
	meta := make(map[string]*types.DatabaseBackupRun, len(resp.Runs))
	for _, r := range resp.Runs {
		if r.Filename != "" {
			if _, ok := meta[r.Filename]; !ok {
				meta[r.Filename] = r
			}
		}
	}
	for i := range files {
		if r, ok := meta[files[i].Name]; ok {
			files[i].Trigger = r.TriggerType
			files[i].Status = r.Status
			files[i].CreatedBy = r.CreatedBy
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].CreatedAt > files[j].CreatedAt })
	resp.Files = files
	return resp
}

func (s *DatabaseBackupService) ListRuns(ctx context.Context) ([]*types.DatabaseBackupRun, error) {
	return s.repo.List(ctx, 50)
}

// ---------- backup ----------

func (s *DatabaseBackupService) StartBackup(
	ctx context.Context,
	trigger string,
	actor string,
) (*types.DatabaseBackupRun, error) {
	if trigger != types.BackupTriggerManual && trigger != types.BackupTriggerScheduled {
		trigger = types.BackupTriggerManual
	}
	if !s.runMu.TryLock() {
		return nil, errBackupBusy
	}
	run := &types.DatabaseBackupRun{
		TriggerType: trigger,
		Status:      types.BackupStatusRunning,
		CreatedBy:   actor,
		StartedAt:   time.Now(),
	}
	if err := s.repo.Create(ctx, run); err != nil {
		s.runMu.Unlock()
		return nil, err
	}
	go s.executeBackup(run)
	return run, nil
}

// executeBackup owns runMu until the agent reports completion.
func (s *DatabaseBackupService) executeBackup(run *types.DatabaseBackupRun) {
	defer s.runMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Minute)
	defer cancel()

	reason := run.TriggerType
	if err := s.callAgent(ctx, http.MethodPost, "/db/backups", map[string]string{"reason": reason}, nil); err != nil {
		s.finishRun(ctx, run, types.BackupStatusFailed, 0, err.Error())
		return
	}

	// The agent answers 202 immediately; poll until the worker clears busy.
	deadline := time.Now().Add(65 * time.Minute)
	var last *types.AgentBackupResult
	for {
		time.Sleep(5 * time.Second)
		st, err := s.agentState(ctx)
		if err != nil {
			if time.Now().After(deadline) {
				s.finishRun(ctx, run, types.BackupStatusFailed, 0, "等待备份结果超时: "+err.Error())
				return
			}
			continue
		}
		last = st.LastBackup
		if !st.Busy {
			break
		}
		if time.Now().After(deadline) {
			s.finishRun(ctx, run, types.BackupStatusFailed, 0, "等待备份结果超时")
			return
		}
	}

	if last == nil || last.Finished == "" {
		s.finishRun(ctx, run, types.BackupStatusFailed, 0, "备份服务未返回结果")
		return
	}
	if !last.OK {
		msg := last.Message
		if msg == "" {
			msg = "备份失败"
		}
		s.finishRun(ctx, run, types.BackupStatusFailed, 0, msg)
		return
	}
	if last.Filename != "" {
		if err := s.repo.SetFilename(ctx, run.ID, last.Filename); err != nil {
			logger.Warnf(ctx, "[database_backup] set filename failed: %v", err)
		}
		run.Filename = last.Filename
	}
	cfg := s.LoadConfig(ctx)
	if cfg.Target == types.BackupTargetMinIO {
		store, storeErr := s.minioStore(ctx, cfg)
		if storeErr == nil {
			storeErr = s.uploadBackupToMinIO(ctx, store, last)
		}
		if storeErr != nil {
			s.finishRun(ctx, run, types.BackupStatusFailed, last.SizeBytes,
				"备份已生成但上传 MinIO 失败，宿主保留副本: "+storeErr.Error())
			return
		}
		if err := s.callAgent(ctx, http.MethodDelete,
			"/db/backups?name="+url.QueryEscape(last.Filename), nil, nil); err != nil {
			logger.Warnf(ctx, "[database_backup] remove host copy %s failed: %v", last.Filename, err)
		}
		if err := s.repo.SetStorage(ctx, run.ID, types.BackupStorageMinIO,
			store.objectKey(last.Filename), store.bucket); err != nil {
			logger.Warnf(ctx, "[database_backup] set storage failed: %v", err)
		}
		run.Storage = types.BackupStorageMinIO
	}
	s.finishRun(ctx, run, types.BackupStatusSuccess, last.SizeBytes, "")
	s.pruneRetention(ctx)
}

func (s *DatabaseBackupService) finishRun(
	ctx context.Context,
	run *types.DatabaseBackupRun,
	status string,
	size int64,
	errMsg string,
) {
	now := time.Now()
	run.Status = status
	run.SizeBytes = size
	run.Error = errMsg
	run.FinishedAt = &now
	if err := s.repo.Finish(ctx, run.ID, status, size, errMsg, now); err != nil {
		logger.Warnf(ctx, "[database_backup] finish run %d failed: %v", run.ID, err)
	}
	if status == types.BackupStatusFailed {
		logger.Warnf(ctx, "[database_backup] run failed: %s", errMsg)
	} else {
		logger.Infof(ctx, "[database_backup] run success: %s (%d bytes)", run.Filename, size)
	}
}

// pruneRetention keeps the newest cfg.MaxKeep dump files and removes the rest,
// including their history rows. Files written outside the UI (pre-release
// dumps) are subject to the same cap.
func (s *DatabaseBackupService) pruneRetention(ctx context.Context) {
	cfg := s.LoadConfig(ctx)
	if cfg.Target == types.BackupTargetMinIO {
		store, err := s.minioStore(ctx, cfg)
		if err != nil {
			logger.Warnf(ctx, "[database_backup] prune skipped: %v", err)
			return
		}
		files, err := s.listMinioBackups(ctx, store)
		if err != nil {
			logger.Warnf(ctx, "[database_backup] prune list failed: %v", err)
			return
		}
		for i, f := range files {
			if int64(i) < cfg.MaxKeep {
				continue
			}
			if err := store.client.RemoveObject(ctx, store.bucket,
				store.objectKey(f.Name), minio.RemoveObjectOptions{}); err != nil {
				logger.Warnf(ctx, "[database_backup] prune object %s failed: %v", f.Name, err)
				continue
			}
			if err := s.repo.DeleteByFilename(ctx, f.Name); err != nil {
				logger.Warnf(ctx, "[database_backup] prune row %s failed: %v", f.Name, err)
			}
		}
		return
	}
	st, err := s.agentState(ctx)
	if err != nil {
		return
	}
	files := append([]agentBackupFile(nil), st.Backups...)
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime > files[j].ModTime })
	for i, f := range files {
		if int64(i) < cfg.MaxKeep {
			continue
		}
		if err := s.callAgent(ctx, http.MethodDelete, "/db/backups?name="+url.QueryEscape(f.Name), nil, nil); err != nil {
			logger.Warnf(ctx, "[database_backup] prune %s failed: %v", f.Name, err)
			continue
		}
		if err := s.repo.DeleteByFilename(ctx, f.Name); err != nil {
			logger.Warnf(ctx, "[database_backup] prune row %s failed: %v", f.Name, err)
		}
	}
}

// ---------- delete / restore / archive ----------

// AdoptHostBackup archives a dump created outside the platform, currently the
// pre-release dump the release-agent writes before it swaps images. The agent
// calls this synchronously while the app container is still running; when the
// call fails it keeps the host copy and proceeds with the deploy, so a MinIO
// outage never blocks a release and the runbook's local fallback still exists.
func (s *DatabaseBackupService) AdoptHostBackup(
	ctx context.Context,
	name string,
) (*types.BackupAdoptResult, error) {
	name = strings.TrimSpace(name)
	if !backupFilenameRe.MatchString(name) || strings.ContainsAny(name, `/\`) {
		return nil, errors.New("备份文件名非法")
	}
	cfg := s.LoadConfig(ctx)
	res := &types.BackupAdoptResult{Storage: cfg.Target}
	if cfg.Target != types.BackupTargetMinIO {
		res.Message = "存储位置为本地，宿主副本保留"
		return res, nil
	}
	res.Required = true
	store, err := s.minioStore(ctx, cfg)
	if err != nil {
		return nil, err
	}

	// A retry after a partially failed round must not download the dump twice.
	if stat, statErr := store.client.StatObject(ctx, store.bucket, store.objectKey(name),
		minio.StatObjectOptions{}); statErr == nil {
		res.Adopted = true
		res.SizeBytes = stat.Size
		res.Message = "MinIO 已存在同名对象，删除宿主副本"
		s.dropHostCopy(ctx, name)
		s.recordPreReleaseRun(ctx, name, stat.Size, store)
		return res, nil
	}

	resp, err := s.openAgentBackup(ctx, name)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	size := resp.ContentLength
	if size <= 0 {
		return nil, errors.New("无法确定备份文件大小")
	}
	if _, err := store.client.PutObject(ctx, store.bucket, store.objectKey(name),
		resp.Body, size, minio.PutObjectOptions{ContentType: "application/octet-stream"}); err != nil {
		return nil, fmt.Errorf("上传 MinIO 失败: %w", err)
	}
	s.dropHostCopy(ctx, name)
	s.recordPreReleaseRun(ctx, name, size, store)
	res.Adopted = true
	res.SizeBytes = size
	res.Message = "已归档到 MinIO"
	return res, nil
}

// dropHostCopy removes the agent-side file after a verified upload. Failure is
// not fatal: the leftover stays visible in the UI as a local file.
func (s *DatabaseBackupService) dropHostCopy(ctx context.Context, name string) {
	if err := s.callAgent(ctx, http.MethodDelete,
		"/db/backups?name="+url.QueryEscape(name), nil, nil); err != nil {
		logger.Warnf(ctx, "[database_backup] remove host copy %s failed: %v", name, err)
	}
}

// recordPreReleaseRun keeps the pre-release dump visible in the task history.
// The file itself is owned by the agent; this row only records the archive.
func (s *DatabaseBackupService) recordPreReleaseRun(
	ctx context.Context,
	name string,
	size int64,
	store *minioStore,
) {
	if existing, err := s.repo.GetByFilename(ctx, name); err == nil && existing != nil {
		return
	}
	now := time.Now()
	run := &types.DatabaseBackupRun{
		Filename:    name,
		TriggerType: types.BackupTriggerPreRelease,
		Status:      types.BackupStatusSuccess,
		SizeBytes:   size,
		CreatedBy:   "release-agent",
		Storage:     types.BackupStorageMinIO,
		ObjectKey:   store.objectKey(name),
		Bucket:      store.bucket,
		StartedAt:   now,
		FinishedAt:  &now,
	}
	if err := s.repo.Create(ctx, run); err != nil {
		logger.Warnf(ctx, "[database_backup] record pre-release run %s failed: %v", name, err)
	}
}

func (s *DatabaseBackupService) DeleteBackup(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("备份文件名不能为空")
	}
	cfg := s.LoadConfig(ctx)
	// The global target only decides where *new* dumps go. Delete must follow
	// the file's recorded location so a leftover host copy can still be
	// removed after switching to MinIO.
	useMinio := cfg.Target == types.BackupTargetMinIO
	if meta, err := s.repo.GetByFilename(ctx, name); err == nil && meta != nil && meta.Storage != "" {
		useMinio = meta.Storage == types.BackupStorageMinIO
	}
	if useMinio {
		store, err := s.minioStore(ctx, cfg)
		if err != nil {
			return err
		}
		if err := store.client.RemoveObject(ctx, store.bucket,
			store.objectKey(name), minio.RemoveObjectOptions{}); err != nil && !isNoSuchKey(err) {
			return fmt.Errorf("删除 MinIO 对象失败: %w", err)
		}
	}
	// Host copy may not exist in minio mode; a 404 here is not a failure.
	if err := s.callAgent(ctx, http.MethodDelete, "/db/backups?name="+url.QueryEscape(name), nil, nil); err != nil {
		logger.Infof(ctx, "[database_backup] host copy %s not removed: %v", name, err)
	}
	if err := s.repo.DeleteByFilename(ctx, name); err != nil {
		logger.Warnf(ctx, "[database_backup] delete row %s failed: %v", name, err)
	}
	return nil
}

// RestoreBackup starts a rollback. The agent stops the app container, swaps
// databases and starts it again, so this process is killed mid-flight; the
// pending run is reconciled on the next startup by ReconcileRestore.
func (s *DatabaseBackupService) RestoreBackup(
	ctx context.Context,
	name string,
	actor string,
) (*types.DatabaseBackupRun, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("备份文件名不能为空")
	}
	if !s.runMu.TryLock() {
		return nil, errBackupBusy
	}
	cfg := s.LoadConfig(ctx)
	// Restore follows the recorded location of this specific dump: a host
	// leftover must remain restorable even when new backups go to MinIO.
	useMinio := cfg.Target == types.BackupTargetMinIO
	if meta, err := s.repo.GetByFilename(ctx, name); err == nil && meta != nil && meta.Storage != "" {
		useMinio = meta.Storage == types.BackupStorageMinIO
	}
	var store *minioStore
	if useMinio {
		var err error
		store, err = s.minioStore(ctx, cfg)
		if err != nil {
			s.runMu.Unlock()
			return nil, err
		}
		if _, err := store.client.StatObject(ctx, store.bucket, store.objectKey(name),
			minio.StatObjectOptions{}); err != nil {
			s.runMu.Unlock()
			return nil, fmt.Errorf("备份对象不存在或不可读: %w", err)
		}
	}
	run := &types.DatabaseBackupRun{
		Filename:    name,
		TriggerType: types.BackupTriggerRestore,
		Status:      types.BackupStatusRunning,
		CreatedBy:   actor,
		StartedAt:   time.Now(),
		Storage:     types.BackupStorageLocal,
	}
	if useMinio {
		run.Storage = types.BackupStorageMinIO
	}
	if err := s.repo.Create(ctx, run); err != nil {
		s.runMu.Unlock()
		return nil, err
	}
	go func() {
		defer s.runMu.Unlock()
		bg, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		defer cancel()
		transient := false
		if store != nil {
			// Pull the object back to the host agent first; restore still runs
			// there because it must stop the app container.
			if err := s.stageBackupFromMinIO(bg, store, name); err != nil {
				s.finishRun(bg, run, types.BackupStatusFailed, 0,
					"从 MinIO 取回备份失败: "+err.Error())
				return
			}
			transient = true
		}
		// Give the HTTP handler time to flush its 202 before the agent kills
		// this process.
		time.Sleep(2 * time.Second)
		body := map[string]any{"name": name, "transient": transient}
		if err := s.callAgent(bg, http.MethodPost, "/db/restore", body, nil); err != nil {
			// Only reachable when the agent refuses before touching the app
			// (e.g. busy / file missing). If the restore did start, this
			// process is already gone and startup reconciliation finalizes it.
			s.finishRun(bg, run, types.BackupStatusFailed, 0, err.Error())
		}
	}()
	return run, nil
}

// ---------- scheduler / reconciliation ----------

func (s *DatabaseBackupService) Start(ctx context.Context) {
	go func() {
		s.ReconcileRestore(ctx)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.scheduledTick(ctx)
			}
		}
	}()
}

func (s *DatabaseBackupService) scheduledTick(ctx context.Context) {
	cfg := s.LoadConfig(ctx)
	if !cfg.Enabled {
		return
	}
	// A run still marked "running" means the previous execution lost its
	// result (e.g. process restart). Let the next tick proceed only after a
	// cool-down so a stuck row cannot pin the schedule forever.
	latest, err := s.repo.LatestScheduled(ctx)
	if err != nil {
		logger.Warnf(ctx, "[database_backup] read latest scheduled run failed: %v", err)
		return
	}
	if latest != nil && latest.Status == types.BackupStatusRunning &&
		time.Since(runAnchor(latest)) < 10*time.Minute {
		return
	}
	// Always anchor on the newest scheduled attempt, whatever its status. A
	// failed dump must not reset the clock to "due" (or fall back to an older
	// success): doing so turned a 48h interval into a retry every 10 minutes.
	if !backupDue(cfg, latest, time.Now()) {
		return
	}
	if latest != nil {
		logger.Infof(ctx,
			"[database_backup] schedule due: mode=%s interval_hours=%d last_run=%d status=%s anchor=%s",
			cfg.Mode, cfg.IntervalHours, latest.ID, latest.Status,
			runAnchor(latest).Local().Format(time.RFC3339))
	}
	if _, err := s.StartBackup(ctx, types.BackupTriggerScheduled, "scheduler"); err != nil {
		if !errors.Is(err, errBackupBusy) {
			logger.Warnf(ctx, "[database_backup] scheduled backup failed to start: %v", err)
		}
	}
}

// runAnchor returns the moment a run should be considered finished for
// scheduling purposes: its finish time when recorded, otherwise its start.
func runAnchor(run *types.DatabaseBackupRun) time.Time {
	if run.FinishedAt != nil {
		return *run.FinishedAt
	}
	return run.StartedAt
}

// backupDue decides whether the next scheduled run should fire now. Both
// modes are anchored on the last scheduled attempt (any status), so a failed
// dump waits for the next interval/day instead of retrying every tick. Manual
// runs never shift the schedule.
func backupDue(cfg types.BackupConfig, last *types.DatabaseBackupRun, now time.Time) bool {
	if last == nil {
		return true
	}
	anchor := runAnchor(last)
	switch cfg.Mode {
	case "interval":
		return now.Sub(anchor) >= time.Duration(cfg.IntervalHours)*time.Hour
	default:
		hour, minute, err := parseDailyTime(cfg.DailyTime)
		if err != nil {
			return false
		}
		target := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
		if now.Before(target) {
			return false
		}
		return anchor.Local().Format("2006-01-02") != now.Format("2006-01-02")
	}
}

// ReconcileRestore finalizes a restore run whose process was killed by the
// container restart. Called once on startup.
func (s *DatabaseBackupService) ReconcileRestore(ctx context.Context) {
	run, err := s.repo.LatestRunningRestore(ctx)
	if err != nil || run == nil {
		if err != nil {
			logger.Warnf(ctx, "[database_backup] reconcile restore failed: %v", err)
		}
		return
	}
	st, err := s.agentState(ctx)
	if err != nil {
		logger.Warnf(ctx, "[database_backup] reconcile restore: agent unavailable: %v", err)
		return
	}
	res := st.LastRestore
	if res != nil && res.Filename == run.Filename && res.Finished != "" {
		status := types.BackupStatusFailed
		if res.OK {
			status = types.BackupStatusSuccess
		}
		s.finishRun(ctx, run, status, 0, res.Message)
		return
	}
	// No matching result: the agent may have refused the request (busy) right
	// before this process was killed. Fail stale rows so they stop looking
	// "in progress" forever.
	if time.Since(run.StartedAt) > 2*time.Hour {
		s.finishRun(ctx, run, types.BackupStatusFailed, 0, "回滚结果未知（未收到备份服务回执）")
	}
}

// ---------- MinIO object store ----------

type minioStore struct {
	client      *minio.Client
	bucket      string
	prefix      string
	backendName string
	endpoint    string
}

func (st *minioStore) objectKey(filename string) string { return st.prefix + filename }

// minioStore resolves the MinIO backend used for dumps. The endpoint comes
// from an administrator-configured storage_backend (not user input), so the
// outbound SSRF guard used for knowledge-base downloads is intentionally not
// applied here; credentials never leave the app.
func (s *DatabaseBackupService) minioStore(
	ctx context.Context,
	cfg types.BackupConfig,
) (*minioStore, error) {
	if cfg.Target != types.BackupTargetMinIO {
		return nil, nil
	}
	var backend types.StorageBackend
	q := s.db.WithContext(ctx).
		Where("provider = ? AND status = ? AND deleted_at IS NULL",
			"minio", types.StorageBackendStatusActive)
	if cfg.BackendID != "" {
		q = q.Where("id = ?", cfg.BackendID)
	}
	if err := q.Order("updated_at DESC").First(&backend).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if cfg.BackendID != "" {
				return nil, fmt.Errorf("备份指定的 MinIO 存储实例 %s 不存在或未启用", cfg.BackendID)
			}
			return nil, errors.New("未找到可用的 MinIO 存储实例，请先在存储管理中添加并启用")
		}
		return nil, err
	}
	c := backend.Config
	endpoint := strings.TrimSpace(c.Endpoint)
	useSSL := c.UseSSL
	switch {
	case strings.HasPrefix(endpoint, "http://"):
		endpoint = strings.TrimPrefix(endpoint, "http://")
		useSSL = false
	case strings.HasPrefix(endpoint, "https://"):
		endpoint = strings.TrimPrefix(endpoint, "https://")
		useSSL = true
	}
	endpoint = strings.TrimSuffix(endpoint, "/")
	if endpoint == "" || c.BucketName == "" {
		return nil, errors.New("MinIO 存储实例缺少 endpoint 或 bucket 配置")
	}
	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(c.AccessKeyID, c.SecretAccessKey, ""),
		Secure: useSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("初始化 MinIO 客户端失败: %w", err)
	}
	return &minioStore{
		client:      client,
		bucket:      c.BucketName,
		prefix:      backupObjectPrefix,
		backendName: backend.Name,
		endpoint:    endpoint,
	}, nil
}

func (s *DatabaseBackupService) listMinioBackups(
	ctx context.Context,
	store *minioStore,
) ([]types.DatabaseBackupFile, error) {
	lctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out := make([]types.DatabaseBackupFile, 0, 16)
	for obj := range store.client.ListObjects(lctx, store.bucket, minio.ListObjectsOptions{
		Prefix: store.prefix, Recursive: true,
	}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		name := strings.TrimPrefix(obj.Key, store.prefix)
		if name == "" || !strings.HasSuffix(name, ".dump") {
			continue
		}
		out = append(out, types.DatabaseBackupFile{
			Name:      name,
			SizeBytes: obj.Size,
			CreatedAt: obj.LastModified.UTC().Format(time.RFC3339),
			Storage:   types.BackupStorageMinIO,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

func (s *DatabaseBackupService) uploadBackupToMinIO(
	ctx context.Context,
	store *minioStore,
	last *types.AgentBackupResult,
) error {
	resp, err := s.openAgentBackup(ctx, last.Filename)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	size := resp.ContentLength
	if size <= 0 {
		size = last.SizeBytes
	}
	if size <= 0 {
		return errors.New("无法确定备份文件大小")
	}
	if _, err := store.client.PutObject(ctx, store.bucket, store.objectKey(last.Filename),
		resp.Body, size, minio.PutObjectOptions{ContentType: "application/octet-stream"}); err != nil {
		return fmt.Errorf("PutObject 失败: %w", err)
	}
	return nil
}

// stageBackupFromMinIO downloads the object and hands it to the host agent,
// because restoring requires pg_restore from the agent container.
func (s *DatabaseBackupService) stageBackupFromMinIO(
	ctx context.Context,
	store *minioStore,
	name string,
) error {
	obj, err := store.client.GetObject(ctx, store.bucket, store.objectKey(name), minio.GetObjectOptions{})
	if err != nil {
		return err
	}
	defer obj.Close()
	stat, err := obj.Stat()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(backupTempDir(), "weknora-restore-*.dump")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, obj); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	f, err := os.Open(tmpName)
	if err != nil {
		return err
	}
	defer f.Close()
	return s.uploadToAgent(ctx, name, f, stat.Size)
}

func backupTempDir() string {
	if st, err := os.Stat("/data"); err == nil && st.IsDir() {
		return "/data"
	}
	return os.TempDir()
}

func (s *DatabaseBackupService) openAgentBackup(ctx context.Context, name string) (*http.Response, error) {
	if !s.available() {
		return nil, s.unavailableErr()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		s.baseURL+"/db/backups/download?name="+url.QueryEscape(name), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Release-Token", s.token)
	resp, err := s.transfer.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载备份失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("备份服务返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return resp, nil
}

func (s *DatabaseBackupService) uploadToAgent(ctx context.Context, name string, r io.Reader, size int64) error {
	if !s.available() {
		return s.unavailableErr()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.baseURL+"/db/backups/upload?name="+url.QueryEscape(name), r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Release-Token", s.token)
	resp, err := s.transfer.Do(req)
	if err != nil {
		return fmt.Errorf("上传备份到宿主失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("备份服务返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

func isNoSuchKey(err error) bool {
	resp := minio.ToErrorResponse(err)
	return resp.Code == "NoSuchKey" || resp.StatusCode == http.StatusNotFound
}
