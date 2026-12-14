-- Retrieval diagnostics, consent, versioned evaluation and verification.
CREATE TABLE IF NOT EXISTS retrieval_traces (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    session_id VARCHAR(36) NOT NULL,
    message_id VARCHAR(36) NOT NULL,
    actor_key VARCHAR(64) NOT NULL,
    source VARCHAR(20) NOT NULL,
    parent_trace_id VARCHAR(36) NOT NULL,
    kb_id VARCHAR(36) NOT NULL,
    status VARCHAR(24) NOT NULL,
    coverage VARCHAR(20) NOT NULL,
    summary JSONB,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS idx_retrieval_traces_message
    ON retrieval_traces (tenant_id, session_id, message_id, created_at);
CREATE INDEX IF NOT EXISTS idx_retrieval_traces_expiry
    ON retrieval_traces (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS retrieval_trace_details (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    trace_id VARCHAR(36) NOT NULL,
    invocation_id INTEGER NOT NULL,
    schema_version INTEGER NOT NULL,
    payload BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_retrieval_trace_details_invocation
    ON retrieval_trace_details (tenant_id, trace_id, invocation_id);
CREATE INDEX IF NOT EXISTS idx_retrieval_trace_details_expiry
    ON retrieval_trace_details (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS answer_feedback (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    session_id VARCHAR(36) NOT NULL,
    message_id VARCHAR(36) NOT NULL,
    actor_key VARCHAR(64) NOT NULL,
    channel_id VARCHAR(128) NOT NULL,
    vote VARCHAR(8) NOT NULL,
    reasons JSONB,
    share_state VARCHAR(24) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_answer_feedback_vote
    ON answer_feedback (tenant_id, session_id, message_id, actor_key, channel_id);
CREATE INDEX IF NOT EXISTS idx_answer_feedback_updated
    ON answer_feedback (tenant_id, vote, updated_at, id);
CREATE INDEX IF NOT EXISTS idx_answer_feedback_expiry
    ON answer_feedback (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS quality_cases (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    kb_id VARCHAR(36) NOT NULL,
    status VARCHAR(20) NOT NULL,
    severity VARCHAR(16) NOT NULL,
    symptom VARCHAR(32) NOT NULL,
    diagnosis VARCHAR(40) NOT NULL,
    expected JSONB,
    assignee_id VARCHAR(36) NOT NULL,
    open_key VARCHAR(64),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_cases_open
    ON quality_cases (tenant_id, kb_id, open_key);
CREATE INDEX IF NOT EXISTS idx_quality_cases_inbox
    ON quality_cases (tenant_id, kb_id, status, updated_at, id);

CREATE TABLE IF NOT EXISTS quality_case_sources (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    case_id VARCHAR(36) NOT NULL,
    feedback_id VARCHAR(36) NOT NULL,
    feedback_version INTEGER NOT NULL,
    trace_ids JSONB,
    submission JSONB,
    projection_state VARCHAR(20) NOT NULL,
    shared_projection JSONB,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_case_sources_receipt
    ON quality_case_sources (tenant_id, feedback_id, feedback_version);
CREATE INDEX IF NOT EXISTS idx_quality_case_sources_timeline
    ON quality_case_sources (tenant_id, case_id, created_at);
CREATE INDEX IF NOT EXISTS idx_quality_case_sources_expiry
    ON quality_case_sources (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS quality_case_events (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    case_id VARCHAR(36) NOT NULL,
    seq INTEGER NOT NULL,
    actor_key VARCHAR(64) NOT NULL,
    action VARCHAR(32) NOT NULL,
    from_state VARCHAR(20) NOT NULL,
    to_state VARCHAR(20) NOT NULL,
    ref_id VARCHAR(36) NOT NULL,
    reason_code VARCHAR(48) NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_case_events_seq
    ON quality_case_events (tenant_id, case_id, seq);

CREATE TABLE IF NOT EXISTS quality_operations (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    actor_key VARCHAR(64) NOT NULL,
    operation VARCHAR(48) NOT NULL,
    target_key VARCHAR(64) NOT NULL,
    token VARCHAR(96) NOT NULL,
    payload_hash VARCHAR(64) NOT NULL,
    resource_id VARCHAR(36) NOT NULL,
    result_version INTEGER NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_operations_receipt
    ON quality_operations (tenant_id, actor_key, operation, target_key, token);
CREATE INDEX IF NOT EXISTS idx_quality_operations_expiry
    ON quality_operations (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS quality_tests (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    kb_id VARCHAR(36) NOT NULL,
    case_id VARCHAR(36) NOT NULL,
    state VARCHAR(24) NOT NULL,
    current_rev INTEGER NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS idx_quality_tests_list
    ON quality_tests (tenant_id, kb_id, state, id);
CREATE INDEX IF NOT EXISTS idx_quality_tests_origin
    ON quality_tests (tenant_id, case_id, id);

CREATE TABLE IF NOT EXISTS quality_test_versions (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    test_id VARCHAR(36) NOT NULL,
    rev INTEGER NOT NULL,
    spec JSONB,
    hash VARCHAR(64) NOT NULL,
    source_id VARCHAR(36) NOT NULL,
    approved_by VARCHAR(36) NOT NULL,
    revoked_at TIMESTAMPTZ,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_test_versions_test
    ON quality_test_versions (tenant_id, test_id, rev);
CREATE INDEX IF NOT EXISTS idx_quality_test_versions_source
    ON quality_test_versions (tenant_id, source_id);

CREATE TABLE IF NOT EXISTS quality_suites (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    kb_id VARCHAR(36) NOT NULL,
    name VARCHAR(192) NOT NULL,
    current_rev INTEGER NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS idx_quality_suites_list
    ON quality_suites (tenant_id, kb_id, updated_at, id);

CREATE TABLE IF NOT EXISTS quality_suite_versions (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    suite_id VARCHAR(36) NOT NULL,
    rev INTEGER NOT NULL,
    members JSONB,
    hash VARCHAR(64) NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_suite_versions_suite
    ON quality_suite_versions (tenant_id, suite_id, rev);

CREATE TABLE IF NOT EXISTS quality_runs (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    kb_id VARCHAR(36) NOT NULL,
    owner_id VARCHAR(36) NOT NULL,
    parent_run_id VARCHAR(36) NOT NULL,
    suite_id VARCHAR(36) NOT NULL,
    suite_rev INTEGER NOT NULL,
    mode VARCHAR(20) NOT NULL,
    profile VARCHAR(20) NOT NULL,
    purpose VARCHAR(20) NOT NULL,
    repair_id VARCHAR(36) NOT NULL,
    manifest JSONB,
    baseline JSONB,
    candidate JSONB,
    metric_version VARCHAR(20) NOT NULL,
    metrics JSONB,
    repeat_count INTEGER NOT NULL,
    status VARCHAR(20) NOT NULL,
    verdict VARCHAR(20) NOT NULL,
    report JSONB,
    expires_at TIMESTAMPTZ NOT NULL,
    deadline TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS idx_quality_runs_list
    ON quality_runs (tenant_id, kb_id, status, created_at, id);
CREATE INDEX IF NOT EXISTS idx_quality_runs_pending
    ON quality_runs (tenant_id, status, updated_at);
CREATE INDEX IF NOT EXISTS idx_quality_runs_expiry
    ON quality_runs (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS quality_run_items (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    run_id VARCHAR(36) NOT NULL,
    test_id VARCHAR(36) NOT NULL,
    test_rev INTEGER NOT NULL,
    arm VARCHAR(12) NOT NULL,
    repeat_no INTEGER NOT NULL,
    status VARCHAR(20) NOT NULL,
    attempt INTEGER NOT NULL,
    lease_token VARCHAR(36) NOT NULL,
    lease_until TIMESTAMPTZ,
    result JSONB,
    error_code VARCHAR(48) NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_run_items_item
    ON quality_run_items (tenant_id, run_id, test_id, test_rev, arm, repeat_no);
CREATE INDEX IF NOT EXISTS idx_quality_run_items_lease
    ON quality_run_items (tenant_id, status, lease_until, run_id);
CREATE INDEX IF NOT EXISTS idx_quality_run_items_test
    ON quality_run_items (tenant_id, test_id, test_rev);

CREATE TABLE IF NOT EXISTS quality_run_slots (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    slot_type VARCHAR(12) NOT NULL,
    slot_no INTEGER NOT NULL,
    run_id VARCHAR(36) NOT NULL,
    item_id VARCHAR(36) NOT NULL,
    lease_token VARCHAR(36) NOT NULL,
    lease_until TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_run_slots_slot
    ON quality_run_slots (tenant_id, slot_type, slot_no);
CREATE INDEX IF NOT EXISTS idx_quality_run_slots_run
    ON quality_run_slots (tenant_id, run_id);

CREATE TABLE IF NOT EXISTS quality_item_reviews (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    item_id VARCHAR(36) NOT NULL,
    reviewer_id VARCHAR(36) NOT NULL,
    round INTEGER NOT NULL,
    decision VARCHAR(20) NOT NULL,
    rubric_version VARCHAR(24) NOT NULL,
    findings JSONB,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_item_reviews_review
    ON quality_item_reviews (tenant_id, item_id, reviewer_id, round);
CREATE INDEX IF NOT EXISTS idx_quality_item_reviews_expiry
    ON quality_item_reviews (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS quality_repairs (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    case_id VARCHAR(36) NOT NULL,
    kind VARCHAR(24) NOT NULL,
    target_ref VARCHAR(128) NOT NULL,
    base_rev VARCHAR(80) NOT NULL,
    draft JSONB,
    required_tests JSONB,
    state VARCHAR(20) NOT NULL,
    applied_rev VARCHAR(80) NOT NULL,
    verification_run_id VARCHAR(36) NOT NULL,
    reviewer_id VARCHAR(36) NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS idx_quality_repairs_case
    ON quality_repairs (tenant_id, case_id, created_at);

CREATE TABLE IF NOT EXISTS quality_experiment_resources (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    run_id VARCHAR(36) NOT NULL,
    arm VARCHAR(12) NOT NULL,
    backend VARCHAR(20) NOT NULL,
    namespace VARCHAR(64) NOT NULL,
    resource_ref VARCHAR(128) NOT NULL,
    ownership_token VARCHAR(36) NOT NULL,
    state VARCHAR(20) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_experiment_resources_resource
    ON quality_experiment_resources (tenant_id, backend, namespace, resource_ref);
CREATE INDEX IF NOT EXISTS idx_quality_experiment_resources_expiry
    ON quality_experiment_resources (tenant_id, state, expires_at);

CREATE TABLE IF NOT EXISTS quality_channel_receipts (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    channel_id VARCHAR(128) NOT NULL,
    actor_key VARCHAR(64) NOT NULL,
    session_id VARCHAR(36) NOT NULL,
    message_id VARCHAR(36) NOT NULL,
    event_key VARCHAR(128) NOT NULL,
    external_id VARCHAR(256) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_channel_receipts_event
    ON quality_channel_receipts (tenant_id, channel_id, event_key);
CREATE INDEX IF NOT EXISTS idx_quality_channel_receipts_lookup
    ON quality_channel_receipts (tenant_id, channel_id, actor_key, external_id);
CREATE INDEX IF NOT EXISTS idx_quality_channel_receipts_expiry
    ON quality_channel_receipts (tenant_id, expires_at);

CREATE TABLE IF NOT EXISTS quality_settings (
    tenant_id BIGINT NOT NULL,
    id VARCHAR(36) NOT NULL,
    version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    mode VARCHAR(12) NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
