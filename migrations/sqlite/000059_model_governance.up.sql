-- UTC epoch milliseconds. Keep immutable model identities after a model is removed.
CREATE TABLE model_governance (
    tenant_id BIGINT PRIMARY KEY,
    revision BIGINT NOT NULL DEFAULT 0,
    document TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE model_usage_events (
    id TEXT PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    call_id TEXT NOT NULL,
    started_ms BIGINT NOT NULL,
    day TEXT NOT NULL,
    duration_ms BIGINT NOT NULL,
    model_id TEXT NOT NULL,
    primary_id TEXT NOT NULL,
    model_name TEXT NOT NULL,
    provider TEXT NOT NULL,
    kind TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    trigger_reason TEXT NOT NULL,
    status TEXT NOT NULL,
    reason TEXT NOT NULL,
    source TEXT NOT NULL,
    purpose TEXT NOT NULL,
    principal TEXT NOT NULL,
    api_key_id TEXT NOT NULL,
    channel_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    kb_id TEXT NOT NULL,
    document_id TEXT NOT NULL,
    data_source_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    automation_id TEXT NOT NULL,
    quality TEXT NOT NULL,
    input_tokens BIGINT NOT NULL,
    output_tokens BIGINT NOT NULL,
    total_tokens BIGINT NOT NULL,
    cache_read BIGINT NOT NULL,
    cache_write BIGINT NOT NULL,
    audio_ms BIGINT NOT NULL,
    cost_micros BIGINT NOT NULL,
    currency TEXT NOT NULL,
    price TEXT NOT NULL,
    reserved_tokens BIGINT NOT NULL,
    reserved_micros BIGINT NOT NULL
);
CREATE INDEX idx_model_events_time ON model_usage_events (tenant_id, started_ms DESC);
CREATE INDEX idx_model_events_day ON model_usage_events (tenant_id, day, model_id);
CREATE INDEX idx_model_events_call ON model_usage_events (tenant_id, call_id);
-- Daily billing counters include pending reservations. Bounded day/month reads do
-- not scan the event history under the admission lock.
CREATE TABLE model_usage_days (
    tenant_id BIGINT NOT NULL,
    scope TEXT NOT NULL,
    target TEXT NOT NULL,
    day TEXT NOT NULL,
    currency TEXT NOT NULL,
    calls BIGINT NOT NULL,
    tokens BIGINT NOT NULL,
    micros BIGINT NOT NULL,
    PRIMARY KEY (tenant_id, scope, target, day, currency)
);
CREATE TABLE model_circuits (
    tenant_id BIGINT NOT NULL,
    model_id TEXT NOT NULL,
    failures INTEGER NOT NULL,
    until_ms BIGINT NOT NULL,
    PRIMARY KEY (tenant_id, model_id)
);
