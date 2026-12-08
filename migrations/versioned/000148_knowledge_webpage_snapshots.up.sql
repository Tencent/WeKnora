CREATE TABLE knowledge_webpage_snapshots (
    knowledge_id VARCHAR(36) PRIMARY KEY REFERENCES knowledges(id) ON DELETE CASCADE,
    source_url TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    markdown TEXT NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL,
    truncated BOOLEAN NOT NULL
);

CREATE FUNCTION clear_knowledge_webpage_snapshot() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM knowledge_webpage_snapshots WHERE knowledge_id = NEW.id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER clear_knowledge_webpage_snapshot
AFTER UPDATE OF deleted_at, source ON knowledges
FOR EACH ROW
WHEN (NEW.deleted_at IS NOT NULL OR OLD.source IS DISTINCT FROM NEW.source)
EXECUTE FUNCTION clear_knowledge_webpage_snapshot();
