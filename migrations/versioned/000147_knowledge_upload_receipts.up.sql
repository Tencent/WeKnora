CREATE TABLE knowledge_upload_receipts (
    knowledge_base_id VARCHAR(36) NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    user_id VARCHAR(36) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    upload_id VARCHAR(128) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL REFERENCES knowledges(id) ON DELETE CASCADE,
    PRIMARY KEY (knowledge_base_id, user_id, upload_id)
);

CREATE INDEX idx_knowledge_upload_receipts_knowledge
    ON knowledge_upload_receipts(knowledge_id);
