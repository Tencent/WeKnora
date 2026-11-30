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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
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

const (
	backupKeyEnabled       = "backup.enabled"
	backupKeyScheduleMode  = "backup.schedule_mode"
	backupKeyIntervalHours = "backup.interval_hours"
	backupKeyDailyTime     = "backup.daily_time"
	backupKeyMaxKeep       = "backup.max_keep"

	backupEnvEnabled       = "WEKNORA_BACKUP_ENABLED"
	backupEnvScheduleMode  = "WEKNORA_BACKUP_SCHEDULE_MODE"
	backupEnvIntervalHours = "WEKNORA_BACKUP_INTERVAL_HOURS"
	backupEnvDailyTime     = "WEKNORA_BACKUP_DAILY_TIME"
	backupEnvMaxKeep       = "WEKNORA_BACKUP_MAX_KEEP"
)

type DatabaseBackupService struct {
	repo     *repository.DatabaseBackupRepository
	settings interfaces.SystemSettingService

	baseURL string
	token   string
	http    *http.Client

	runMu sync.Mutex
}

func NewDatabaseBackupService(
	repo *repository.DatabaseBackupRepository,
	settings interfaces.SystemSettingService,
) *DatabaseBackupService {
	return &DatabaseBackupService{
		repo:     repo,
		settings: settings,
		baseURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("RELEASE_AGENT_URL")), "/"),
		token:    strings.TrimSpace(os.Getenv("RELEASE_AGENT_TOKEN")),
		http:     &http.Client{Timeout: 15 * time.Second},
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
	}
	if cfg.Mode != "interval" && cfg.Mode != "daily" {
		cfg.Mode = "daily"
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

	st, err := s.agentState(ctx)
	if err != nil {
		resp.AgentAvailable = false
		resp.AgentError = err.Error()
		return resp
	}
	resp.AgentAvailable = true
	resp.Busy = st.Busy
	resp.Stage = st.Stage
	resp.LastBackup = st.LastBackup
	resp.LastRestore = st.LastRestore

	// Join run metadata onto the agent's file list so the UI can show who
	// triggered each dump without a second lookup table.
	meta := make(map[string]*types.DatabaseBackupRun, len(resp.Runs))
	for _, r := range resp.Runs {
		if r.Filename != "" {
			if _, ok := meta[r.Filename]; !ok {
				meta[r.Filename] = r
			}
		}
	}
	for _, f := range st.Backups {
		item := types.DatabaseBackupFile{
			Name:      f.Name,
			SizeBytes: f.SizeBytes,
			CreatedAt: f.ModTime,
		}
		if r, ok := meta[f.Name]; ok {
			item.Trigger = r.TriggerType
			item.Status = r.Status
			item.CreatedBy = r.CreatedBy
		}
		resp.Files = append(resp.Files, item)
	}
	sort.Slice(resp.Files, func(i, j int) bool {
		return resp.Files[i].CreatedAt > resp.Files[j].CreatedAt
	})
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

// ---------- delete / restore ----------

func (s *DatabaseBackupService) DeleteBackup(ctx context.Context, name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("备份文件名不能为空")
	}
	if err := s.callAgent(ctx, http.MethodDelete, "/db/backups?name="+url.QueryEscape(name), nil, nil); err != nil {
		return err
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
	run := &types.DatabaseBackupRun{
		Filename:    name,
		TriggerType: types.BackupTriggerRestore,
		Status:      types.BackupStatusRunning,
		CreatedBy:   actor,
		StartedAt:   time.Now(),
	}
	if err := s.repo.Create(ctx, run); err != nil {
		s.runMu.Unlock()
		return nil, err
	}
	go func() {
		defer s.runMu.Unlock()
		// Give the HTTP handler time to flush its 202 before the agent kills
		// this process.
		time.Sleep(2 * time.Second)
		bg, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := s.callAgent(bg, http.MethodPost, "/db/restore", map[string]string{"name": name}, nil); err != nil {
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
	// A failed attempt must not be retried every tick: require a 10 minute
	// cool-down. A run still marked "running" means the previous execution
	// lost its result (e.g. process restart); let the new tick proceed only
	// after the same cool-down.
	latest, err := s.repo.LatestScheduled(ctx)
	if err != nil {
		logger.Warnf(ctx, "[database_backup] read latest scheduled run failed: %v", err)
		return
	}
	if latest != nil {
		anchor := latest.StartedAt
		if latest.FinishedAt != nil {
			anchor = *latest.FinishedAt
		}
		if latest.Status != types.BackupStatusSuccess && time.Since(anchor) < 10*time.Minute {
			return
		}
	}
	last, err := s.repo.LatestScheduledSuccess(ctx)
	if err != nil {
		logger.Warnf(ctx, "[database_backup] read schedule anchor failed: %v", err)
		return
	}
	if !backupDue(cfg, last, time.Now()) {
		return
	}
	if _, err := s.StartBackup(ctx, types.BackupTriggerScheduled, "scheduler"); err != nil {
		if !errors.Is(err, errBackupBusy) {
			logger.Warnf(ctx, "[database_backup] scheduled backup failed to start: %v", err)
		}
	}
}

// backupDue decides whether the next scheduled run should fire now. Anchoring
// on the last *scheduled success* means manual backups never reset the clock.
func backupDue(cfg types.BackupConfig, last *types.DatabaseBackupRun, now time.Time) bool {
	if last == nil {
		return true
	}
	anchor := last.StartedAt
	if last.FinishedAt != nil {
		anchor = *last.FinishedAt
	}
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
