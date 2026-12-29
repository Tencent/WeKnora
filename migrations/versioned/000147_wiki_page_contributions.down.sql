DROP TRIGGER IF EXISTS trg_wiki_drop_deleted_contributions ON wiki_pages;
DROP FUNCTION IF EXISTS wiki_drop_deleted_contributions();
DROP TABLE IF EXISTS wiki_page_contributions;
ALTER TABLE wiki_pages DROP COLUMN contribution_version;
