CREATE TABLE wechat_notice_subscriptions (
    app_id TEXT NOT NULL,
    template_id TEXT NOT NULL,
    tenant_id BIGINT NOT NULL,
    user_id VARCHAR(36) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject TEXT NOT NULL,
    destination TEXT NOT NULL,
    authorized_at TIMESTAMP NOT NULL,
    PRIMARY KEY (app_id, template_id, tenant_id, user_id)
);

CREATE TABLE wechat_notice_deliveries (
    app_id TEXT NOT NULL,
    template_id TEXT NOT NULL,
    notification_id VARCHAR(36) NOT NULL,
    tenant_id BIGINT NOT NULL,
    user_id VARCHAR(36) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject TEXT NOT NULL,
    destination TEXT NOT NULL,
    kind TEXT NOT NULL,
    status TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    next_attempt_at TIMESTAMP NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    PRIMARY KEY (app_id, template_id, notification_id)
);
CREATE INDEX idx_wechat_notice_deliveries_queue
    ON wechat_notice_deliveries (app_id, template_id, status, next_attempt_at);
CREATE INDEX idx_wechat_notice_deliveries_owner
    ON wechat_notice_deliveries (app_id, template_id, tenant_id, user_id, updated_at);
