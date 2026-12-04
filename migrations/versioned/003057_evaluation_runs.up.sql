-- Native evaluation execution receipts. Never reuse an upstream migration number.
CREATE TABLE IF NOT EXISTS evaluation_runs (
 tenant_id BIGINT NOT NULL, id TEXT NOT NULL, fingerprint TEXT NOT NULL,
 state TEXT NOT NULL, control TEXT NOT NULL, stage TEXT NOT NULL,
 owner TEXT NOT NULL DEFAULT '', lease_until TIMESTAMPTZ,
 config_json TEXT NOT NULL, snapshot_json TEXT NOT NULL DEFAULT '{}',
 revision BIGINT NOT NULL DEFAULT 0, kb_id TEXT NOT NULL DEFAULT '',
 knowledge_id TEXT NOT NULL DEFAULT '', total INTEGER NOT NULL CHECK(total BETWEEN 1 AND 300),
 finished INTEGER NOT NULL DEFAULT 0, step_budget INTEGER NOT NULL CHECK(step_budget BETWEEN 2 AND 301),
 steps_started INTEGER NOT NULL DEFAULT 0, error_code TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS evaluation_runs_history ON evaluation_runs(tenant_id,created_at DESC,id);
CREATE INDEX IF NOT EXISTS evaluation_runs_lease ON evaluation_runs(state,lease_until);
CREATE TABLE IF NOT EXISTS evaluation_run_items (
 tenant_id BIGINT NOT NULL, run_id TEXT NOT NULL, item_index INTEGER NOT NULL CHECK(item_index>=-1),
 invocation_id TEXT NOT NULL, state TEXT NOT NULL, input_json TEXT NOT NULL,
 outcome_json TEXT NOT NULL DEFAULT '{}', error_code TEXT NOT NULL DEFAULT '',
 started_at TIMESTAMPTZ NOT NULL, finished_at TIMESTAMPTZ, latency_ms BIGINT NOT NULL DEFAULT 0,
 PRIMARY KEY(tenant_id,run_id,item_index),
 FOREIGN KEY(tenant_id,run_id) REFERENCES evaluation_runs(tenant_id,id) ON DELETE RESTRICT
);
CREATE TABLE IF NOT EXISTS evaluation_run_admission (
 id INTEGER PRIMARY KEY CHECK(id=1), revision BIGINT NOT NULL DEFAULT 0
);
INSERT INTO evaluation_run_admission(id,revision) VALUES(1,0) ON CONFLICT(id) DO NOTHING;
