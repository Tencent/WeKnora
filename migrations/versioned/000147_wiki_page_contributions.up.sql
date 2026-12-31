-- A page ID binds the KB and slug to one incarnation of the page.
-- Keep source sections out of the full-text body and its revision history.
ALTER TABLE wiki_pages ADD COLUMN contribution_version BIGINT NOT NULL DEFAULT 0;
CREATE TABLE wiki_page_contributions (
    page_id VARCHAR(36) NOT NULL REFERENCES wiki_pages(id) ON DELETE CASCADE,
    knowledge_id VARCHAR(128) NOT NULL,
    content TEXT NOT NULL,
    chunk_refs JSONB NOT NULL,
    PRIMARY KEY (page_id, knowledge_id)
);

-- The application soft-deletes pages, including bulk KB teardown.
CREATE FUNCTION wiki_drop_deleted_contributions() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM wiki_page_contributions WHERE page_id = NEW.id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_wiki_drop_deleted_contributions
    AFTER UPDATE OF deleted_at ON wiki_pages
    FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
    EXECUTE FUNCTION wiki_drop_deleted_contributions();
