-- A page ID binds the KB and slug to one incarnation of the page.
-- Keep source sections out of the full-text body and its revision history.
ALTER TABLE wiki_pages ADD COLUMN contribution_version INTEGER NOT NULL DEFAULT 0;
CREATE TABLE wiki_page_contributions (
    page_id VARCHAR(36) NOT NULL REFERENCES wiki_pages(id) ON DELETE CASCADE,
    knowledge_id VARCHAR(128) NOT NULL,
    content TEXT NOT NULL,
    chunk_refs TEXT NOT NULL,
    PRIMARY KEY (page_id, knowledge_id)
);

CREATE TRIGGER trg_wiki_drop_deleted_contributions
AFTER UPDATE OF deleted_at ON wiki_pages
WHEN OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL
BEGIN
    DELETE FROM wiki_page_contributions WHERE page_id = NEW.id;
END;
