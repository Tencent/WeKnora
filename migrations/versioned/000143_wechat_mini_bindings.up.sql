CREATE TABLE wechat_mini_bindings (
    app_id TEXT NOT NULL,
    subject TEXT NOT NULL,
    user_id VARCHAR(36) REFERENCES users(id) ON DELETE CASCADE,
    pending_email TEXT NOT NULL DEFAULT '',
    lease TEXT NOT NULL DEFAULT '',
    lease_until BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (app_id, subject),
    UNIQUE (app_id, user_id)
);
