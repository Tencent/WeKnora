package types

import "time"

// Database backup / restore. Execution lives on the host release-agent
// (pg_dump / pg_restore must match the server major version and a restore has
// to stop the app container); this table is the platform-side history.

const (
	BackupTriggerManual    = "manual"
	BackupTriggerScheduled = "scheduled"
	BackupTriggerRestore   = "restore"
	// BackupTriggerPreRelease marks a dump created by the host release-agent
	// during a deploy and archived into MinIO by the platform.
	BackupTriggerPreRelease = "pre_release"

	BackupStatusRunning = "running"
	BackupStatusSuccess = "success"
	BackupStatusFailed  = "failed"

	// BackupTargetLocal keeps dumps on the host release-agent backup_dir.
	// BackupTargetMinIO uploads them to the configured MinIO bucket and removes
	// the host copy after a verified upload.
	BackupTargetLocal = "local"
	BackupTargetMinIO = "minio"

	BackupStorageLocal = "local"
	BackupStorageMinIO = "minio"
)

// DatabaseBackupRun is one backup or restore attempt. Rows are written before
// the agent call so a crash mid-run still leaves a visible "running" record
// that the next startup reconciles.
type DatabaseBackupRun struct {
	ID          uint64 `gorm:"primaryKey" json:"id"`
	Filename    string `gorm:"type:varchar(255);not null;default:''" json:"filename"`
	TriggerType string `gorm:"column:trigger_type;type:varchar(16);not null;default:'manual'" json:"trigger_type"`
	Status      string `gorm:"type:varchar(16);not null;default:'running'" json:"status"`
	SizeBytes   int64  `gorm:"not null;default:0" json:"size_bytes"`
	Error       string `gorm:"type:text;not null;default:''" json:"error"`
	CreatedBy   string `gorm:"type:varchar(64);not null;default:''" json:"created_by"`
	// Storage is "local" or "minio"; ObjectKey/Bucket are only set for minio.
	Storage    string     `gorm:"type:varchar(16);not null;default:'local'" json:"storage"`
	ObjectKey  string     `gorm:"type:varchar(512);not null;default:''" json:"object_key,omitempty"`
	Bucket     string     `gorm:"type:varchar(255);not null;default:''" json:"bucket,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

func (DatabaseBackupRun) TableName() string { return "database_backup_runs" }

// DatabaseBackupFile is one dump file reported by the release-agent.
type DatabaseBackupFile struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at"`
	// Trigger / Status / CreatedBy are joined from DatabaseBackupRun when the
	// filename matches a recorded run; empty for files created outside the UI
	// (e.g. the pre-release backup written by the deploy flow).
	Trigger   string `json:"trigger,omitempty"`
	Status    string `json:"status,omitempty"`
	CreatedBy string `json:"created_by,omitempty"`
	// Storage tells the UI where this dump lives: "local" (host backup_dir)
	// or "minio".
	Storage string `json:"storage"`
}

// AgentBackupResult mirrors the release-agent's last backup result.
type AgentBackupResult struct {
	OK        bool   `json:"ok"`
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
	Message   string `json:"message"`
	Started   string `json:"started"`
	Finished  string `json:"finished"`
}

// AgentRestoreStep mirrors one restore step reported by the agent.
type AgentRestoreStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	At     string `json:"at"`
}

// AgentRestoreResult mirrors the release-agent's last restore result.
type AgentRestoreResult struct {
	OK       bool               `json:"ok"`
	Filename string             `json:"filename"`
	Message  string             `json:"message"`
	Started  string             `json:"started"`
	Finished string             `json:"finished"`
	Steps    []AgentRestoreStep `json:"steps,omitempty"`
}

// BackupStorageInfo describes where new dumps are written, for the UI banner.
type BackupStorageInfo struct {
	Target      string `json:"target"` // local | minio
	Provider    string `json:"provider,omitempty"`
	BackendName string `json:"backend_name,omitempty"`
	Bucket      string `json:"bucket,omitempty"`
	Endpoint    string `json:"endpoint,omitempty"`
	Available   bool   `json:"available"`
	Error       string `json:"error,omitempty"`
}

// PreReleaseBackupConfig is the resolved configuration for the dump the host
// release-agent takes before a production deploy. Target and MaxKeep fall back
// to the scheduled backup config when the pre-release keys are empty / zero, so
// upgrading an existing deployment keeps its previous behaviour.
type PreReleaseBackupConfig struct {
	Enabled bool   `json:"enabled"`
	Target  string `json:"target"`   // local | minio
	MaxKeep int64  `json:"max_keep"` // 1-365
}

// DatabaseBackupsResponse is the payload for GET /system/admin/database/backups.
type DatabaseBackupsResponse struct {
	AgentAvailable bool                 `json:"agent_available"`
	AgentError     string               `json:"agent_error,omitempty"`
	Busy           bool                 `json:"busy"`
	Stage          string               `json:"stage"`
	Files          []DatabaseBackupFile `json:"files"`
	Runs           []*DatabaseBackupRun `json:"runs"`
	LastBackup     *AgentBackupResult   `json:"last_backup,omitempty"`
	LastRestore    *AgentRestoreResult  `json:"last_restore,omitempty"`
	Storage        BackupStorageInfo    `json:"storage"`
	// PreReleaseStorage describes where pre-release dumps are archived. It can
	// differ from Storage, so the UI shows both instead of reusing one banner.
	PreReleaseStorage BackupStorageInfo `json:"pre_release_storage"`
}

// BackupAdoptResult reports whether a host-side dump had to be archived.
// Required is false when the configured target is local: the agent then keeps
// its copy and the deploy continues.
type BackupAdoptResult struct {
	Required  bool   `json:"required"`
	Adopted   bool   `json:"adopted"`
	Storage   string `json:"storage"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	Message   string `json:"message,omitempty"`
}

// BackupConfig is the resolved schedule configuration (system_settings keys
// backup.*). Values are validated/clamped by the backup service before use.
type BackupConfig struct {
	Enabled       bool   `json:"enabled"`
	Mode          string `json:"mode"` // interval | daily
	IntervalHours int64  `json:"interval_hours"`
	DailyTime     string `json:"daily_time"` // HH:MM, server local time
	MaxKeep       int64  `json:"max_keep"`
	Target        string `json:"target"`           // local | minio
	BackendID     string `json:"minio_backend_id"` // optional explicit backend
}
