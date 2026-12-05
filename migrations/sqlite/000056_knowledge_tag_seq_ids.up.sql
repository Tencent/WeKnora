CREATE TABLE knowledge_tag_seq_ids (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    last_seq_id INTEGER NOT NULL
);
INSERT INTO knowledge_tag_seq_ids (id, last_seq_id)
SELECT 1, COALESCE(MAX(seq_id), 0) FROM knowledge_tags;
