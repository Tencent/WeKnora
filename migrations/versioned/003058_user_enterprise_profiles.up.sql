CREATE TABLE user_enterprise_profiles (
 user_id VARCHAR(36) PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 real_name TEXT NOT NULL DEFAULT '',
 xm_name TEXT NOT NULL DEFAULT '',
 rj_name TEXT NOT NULL DEFAULT '',
 org_unit_id TEXT NOT NULL DEFAULT '',
 org_unit_code TEXT NOT NULL DEFAULT '',
 org_unit_name TEXT NOT NULL DEFAULT '',
 org_path TEXT NOT NULL DEFAULT '',
 position_code TEXT NOT NULL DEFAULT '',
 position_classify TEXT NOT NULL DEFAULT '',
 headcount_type_code TEXT NOT NULL DEFAULT '',
 staff_type_code TEXT NOT NULL DEFAULT '',
 personnel_category_code TEXT NOT NULL DEFAULT '',
 last_synced_at TIMESTAMP NOT NULL,
 created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
 updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE user_enterprise_profile_audits (id VARCHAR(36) PRIMARY KEY, user_id VARCHAR(36) NOT NULL REFERENCES users(id) ON DELETE CASCADE, changed_fields TEXT NOT NULL, created_at TIMESTAMP NOT NULL);
CREATE INDEX idx_enterprise_profile_audit_user ON user_enterprise_profile_audits(user_id, created_at);
CREATE TABLE user_enterprise_profile_sync_failures (user_id VARCHAR(36) PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, last_failed_at TIMESTAMP NOT NULL, attempts INTEGER NOT NULL DEFAULT 1);
