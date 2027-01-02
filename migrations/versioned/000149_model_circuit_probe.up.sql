-- The admitted half-open probe. Other calls keep failing over until it settles
-- or its lease (until_ms) lapses, e.g. when the probing worker crashed.
ALTER TABLE model_circuits ADD COLUMN probe_id VARCHAR(36) NOT NULL DEFAULT '';
