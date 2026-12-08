CREATE TABLE knowledge_webpage_snapshots (
    knowledge_id VARCHAR(36) PRIMARY KEY REFERENCES knowledges(id) ON DELETE CASCADE,
    source_url TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    markdown TEXT NOT NULL,
    captured_at DATETIME NOT NULL,
    truncated BOOLEAN NOT NULL
);

CREATE TRIGGER clear_knowledge_webpage_snapshot
AFTER UPDATE OF deleted_at, source ON knowledges
WHEN NEW.deleted_at IS NOT NULL OR OLD.source IS NOT NEW.source
BEGIN
    DELETE FROM knowledge_webpage_snapshots WHERE knowledge_id = NEW.id;
END;
