-- A request may finish well before its document or batch. The queue
-- row owns these private intermediates, including on cancellation.
CREATE TABLE wiki_ingest_map_steps (
    pending_op_id INTEGER NOT NULL REFERENCES task_pending_ops(id) ON DELETE CASCADE,
    source_attempt INTEGER NOT NULL,
    request_hash VARCHAR(64) NOT NULL,
    payload BLOB NOT NULL,
    PRIMARY KEY (pending_op_id, source_attempt, request_hash)
);
