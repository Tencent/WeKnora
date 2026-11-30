-- Independent HTTP-attempt ledger. No prompt, source text, credentials or model
-- output is stored here. Nullable usage means unknown, not measured zero.
CREATE TABLE IF NOT EXISTS physical_model_calls (
    physical_call_id VARCHAR(32) PRIMARY KEY,
    owner_instance_id VARCHAR(32) NOT NULL,
    tenant_id BIGINT NOT NULL,
    logical_operation_id VARCHAR(255) NOT NULL,
    model_id VARCHAR(128) NOT NULL,
    metadata JSONB NOT NULL,
    request_started_at TIMESTAMPTZ NOT NULL,
    request_written_at TIMESTAMPTZ,
    request_write_error_class VARCHAR(32),
    response_headers_received_at TIMESTAMPTZ,
    response_received_at TIMESTAMPTZ,
    outcome VARCHAR(32) NOT NULL DEFAULT 'outcome_unknown',
    http_status INTEGER,
    provider_request_id VARCHAR(256),
    error_class VARCHAR(32),
    input_tokens BIGINT CHECK (input_tokens >= 0),
    output_tokens BIGINT CHECK (output_tokens >= 0),
    cached_input_tokens BIGINT CHECK (cached_input_tokens >= 0),
    provider_usage JSONB,
    response_hash VARCHAR(64),
    body_complete BOOLEAN NOT NULL DEFAULT FALSE,
    persistence_status VARCHAR(32) NOT NULL DEFAULT 'not_observed'
);
CREATE INDEX IF NOT EXISTS idx_physical_model_calls_tenant_started
    ON physical_model_calls (tenant_id, request_started_at DESC);
CREATE INDEX IF NOT EXISTS idx_physical_model_calls_logical
    ON physical_model_calls (logical_operation_id, request_started_at);
CREATE INDEX IF NOT EXISTS idx_physical_model_calls_generation
    ON physical_model_calls (tenant_id, (metadata->>'generation_id'));
CREATE INDEX IF NOT EXISTS idx_physical_model_calls_started
    ON physical_model_calls USING BRIN (request_started_at);
CREATE INDEX IF NOT EXISTS idx_physical_model_calls_unfinished
    ON physical_model_calls (owner_instance_id, request_started_at)
    WHERE response_received_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_physical_model_calls_provider_id
    ON physical_model_calls (provider_request_id)
    WHERE provider_request_id IS NOT NULL;
