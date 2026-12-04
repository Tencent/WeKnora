-- Semantic clocks are separate from publication fingerprint rows.
CREATE TABLE knowledge_content_clocks(entry_id TEXT PRIMARY KEY,knowledge_base_id TEXT NOT NULL,
 digest TEXT NOT NULL,removed BOOLEAN NOT NULL DEFAULT 0,changed_at DATETIME);
CREATE TABLE knowledge_base_content_clocks(knowledge_base_id TEXT PRIMARY KEY,changed_at DATETIME NOT NULL);
INSERT INTO knowledge_content_clocks SELECT 'knowledge:'||k.id,k.knowledge_base_id,json_array(k.title,k.file_name,CASE WHEN k.type<>'manual' THEN k.file_hash END,k.source,k.folder_path,CASE WHEN k.type='manual' THEN json_extract(k.metadata,'$.content') END,json(k.custom_metadata)),k.deleted_at IS NOT NULL,NULL FROM knowledges k;
INSERT INTO knowledge_content_clocks SELECT 'faq:'||id,knowledge_base_id,CASE WHEN json_type(c.metadata,'$.standard_question') IS NOT NULL THEN json_array(json_extract(c.metadata,'$.standard_question'),json_extract(c.metadata,'$.answers'),json_extract(c.metadata,'$.similar_questions'),json_extract(c.metadata,'$.negative_questions')) ELSE c.content END,deleted_at IS NOT NULL,NULL FROM chunks c WHERE chunk_type='faq';
INSERT OR IGNORE INTO knowledge_content_clocks SELECT 'personal:'||o.scope_id,k.knowledge_base_id,json_array(json_extract(o.payload,'$.file_sha256'),k.title,k.file_name,k.source,k.folder_path),0,NULL FROM task_pending_ops o JOIN knowledges k ON k.id=o.scope_id WHERE o.scope='personal_exact_receipt_v1' AND o.op='published' AND COALESCE(json_extract(o.payload,'$.file_sha256'),'')<>'';
CREATE TRIGGER knowhub_clock_insert AFTER INSERT ON knowledge_content_clocks WHEN NEW.changed_at IS NOT NULL BEGIN
 INSERT INTO knowledge_base_content_clocks VALUES(NEW.knowledge_base_id,NEW.changed_at)
 ON CONFLICT(knowledge_base_id) DO UPDATE SET changed_at=MAX(changed_at,excluded.changed_at);
END;
CREATE TRIGGER knowhub_clock_update AFTER UPDATE ON knowledge_content_clocks WHEN NEW.changed_at IS NOT NULL BEGIN
 INSERT INTO knowledge_base_content_clocks VALUES(OLD.knowledge_base_id,NEW.changed_at)
 ON CONFLICT(knowledge_base_id) DO UPDATE SET changed_at=MAX(changed_at,excluded.changed_at);
 INSERT INTO knowledge_base_content_clocks VALUES(NEW.knowledge_base_id,NEW.changed_at)
 ON CONFLICT(knowledge_base_id) DO UPDATE SET changed_at=MAX(changed_at,excluded.changed_at);
END;
CREATE TRIGGER knowhub_knowledge_clock_insert AFTER INSERT ON knowledges WHEN (NEW.channel<>'feishu_personal' OR EXISTS(SELECT 1 FROM knowledge_content_clocks WHERE entry_id='personal:'||NEW.id)) BEGIN
INSERT INTO knowledge_content_clocks VALUES('knowledge:'||NEW.id,NEW.knowledge_base_id,json_array(NEW.title,NEW.file_name,CASE WHEN NEW.type<>'manual' THEN NEW.file_hash END,NEW.source,NEW.folder_path,CASE WHEN NEW.type='manual' THEN json_extract(NEW.metadata,'$.content') END,json(NEW.custom_metadata)),NEW.deleted_at IS NOT NULL,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(entry_id) DO UPDATE SET knowledge_base_id=excluded.knowledge_base_id,
 digest=excluded.digest,removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
END;
CREATE TRIGGER knowhub_faq_clock_insert AFTER INSERT ON chunks WHEN NEW.chunk_type='faq' BEGIN
INSERT INTO knowledge_content_clocks VALUES('faq:'||NEW.id,NEW.knowledge_base_id,CASE WHEN json_type(NEW.metadata,'$.standard_question') IS NOT NULL THEN json_array(json_extract(NEW.metadata,'$.standard_question'),json_extract(NEW.metadata,'$.answers'),json_extract(NEW.metadata,'$.similar_questions'),json_extract(NEW.metadata,'$.negative_questions')) ELSE NEW.content END,NEW.deleted_at IS NOT NULL,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(entry_id) DO UPDATE SET knowledge_base_id=excluded.knowledge_base_id,
 digest=excluded.digest,removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
END;
CREATE TRIGGER knowhub_knowledge_clock_update AFTER UPDATE ON knowledges WHEN (NEW.channel<>'feishu_personal' OR EXISTS(SELECT 1 FROM knowledge_content_clocks WHERE entry_id='personal:'||NEW.id)) AND (json_array(NEW.title,NEW.file_name,CASE WHEN NEW.type<>'manual' THEN NEW.file_hash END,NEW.source,NEW.folder_path,CASE WHEN NEW.type='manual' THEN json_extract(NEW.metadata,'$.content') END,json(NEW.custom_metadata)) IS NOT json_array(OLD.title,OLD.file_name,CASE WHEN OLD.type<>'manual' THEN OLD.file_hash END,OLD.source,OLD.folder_path,CASE WHEN OLD.type='manual' THEN json_extract(OLD.metadata,'$.content') END,json(OLD.custom_metadata)) OR NEW.knowledge_base_id IS NOT OLD.knowledge_base_id OR (NEW.deleted_at IS NULL)<>(OLD.deleted_at IS NULL)) AND (NEW.channel<>'feishu_personal' OR NEW.folder_path IS NOT OLD.folder_path OR (NEW.deleted_at IS NULL)<>(OLD.deleted_at IS NULL)) BEGIN
INSERT INTO knowledge_content_clocks VALUES('knowledge:'||NEW.id,NEW.knowledge_base_id,json_array(NEW.title,NEW.file_name,CASE WHEN NEW.type<>'manual' THEN NEW.file_hash END,NEW.source,NEW.folder_path,CASE WHEN NEW.type='manual' THEN json_extract(NEW.metadata,'$.content') END,json(NEW.custom_metadata)),NEW.deleted_at IS NOT NULL,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(entry_id) DO UPDATE SET knowledge_base_id=excluded.knowledge_base_id,
 digest=excluded.digest,removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
END;
CREATE TRIGGER knowhub_faq_clock_update AFTER UPDATE ON chunks WHEN NEW.chunk_type='faq' AND (CASE WHEN json_type(NEW.metadata,'$.standard_question') IS NOT NULL THEN json_array(json_extract(NEW.metadata,'$.standard_question'),json_extract(NEW.metadata,'$.answers'),json_extract(NEW.metadata,'$.similar_questions'),json_extract(NEW.metadata,'$.negative_questions')) ELSE NEW.content END IS NOT CASE WHEN json_type(OLD.metadata,'$.standard_question') IS NOT NULL THEN json_array(json_extract(OLD.metadata,'$.standard_question'),json_extract(OLD.metadata,'$.answers'),json_extract(OLD.metadata,'$.similar_questions'),json_extract(OLD.metadata,'$.negative_questions')) ELSE OLD.content END OR NEW.knowledge_base_id IS NOT OLD.knowledge_base_id OR (NEW.deleted_at IS NULL)<>(OLD.deleted_at IS NULL)) BEGIN
INSERT INTO knowledge_content_clocks VALUES('faq:'||NEW.id,NEW.knowledge_base_id,CASE WHEN json_type(NEW.metadata,'$.standard_question') IS NOT NULL THEN json_array(json_extract(NEW.metadata,'$.standard_question'),json_extract(NEW.metadata,'$.answers'),json_extract(NEW.metadata,'$.similar_questions'),json_extract(NEW.metadata,'$.negative_questions')) ELSE NEW.content END,NEW.deleted_at IS NOT NULL,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(entry_id) DO UPDATE SET knowledge_base_id=excluded.knowledge_base_id,
 digest=excluded.digest,removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
END;
CREATE TRIGGER knowhub_knowledge_clock_delete AFTER DELETE ON knowledges WHEN (OLD.channel<>'feishu_personal' OR EXISTS(SELECT 1 FROM knowledge_content_clocks WHERE entry_id='personal:'||OLD.id)) BEGIN
INSERT INTO knowledge_content_clocks VALUES('knowledge:'||OLD.id,OLD.knowledge_base_id,json_array(OLD.title,OLD.file_name,CASE WHEN OLD.type<>'manual' THEN OLD.file_hash END,OLD.source,OLD.folder_path,CASE WHEN OLD.type='manual' THEN json_extract(OLD.metadata,'$.content') END,json(OLD.custom_metadata)),1,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(entry_id) DO UPDATE SET knowledge_base_id=excluded.knowledge_base_id,
 digest=excluded.digest,removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
END;
CREATE TRIGGER knowhub_faq_clock_delete AFTER DELETE ON chunks WHEN OLD.chunk_type='faq' BEGIN
INSERT INTO knowledge_content_clocks VALUES('faq:'||OLD.id,OLD.knowledge_base_id,CASE WHEN json_type(OLD.metadata,'$.standard_question') IS NOT NULL THEN json_array(json_extract(OLD.metadata,'$.standard_question'),json_extract(OLD.metadata,'$.answers'),json_extract(OLD.metadata,'$.similar_questions'),json_extract(OLD.metadata,'$.negative_questions')) ELSE OLD.content END,1,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(entry_id) DO UPDATE SET knowledge_base_id=excluded.knowledge_base_id,
 digest=excluded.digest,removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
END;
CREATE TRIGGER knowhub_personal_clock_insert AFTER INSERT ON task_pending_ops
 WHEN NEW.scope='personal_exact_receipt_v1' AND NEW.op='published'
 AND COALESCE(json_extract(NEW.payload,'$.file_sha256'),'')<>'' BEGIN
 INSERT INTO knowledge_content_clocks
 SELECT 'personal:'||NEW.scope_id,k.knowledge_base_id,
 json_array(json_extract(NEW.payload,'$.file_sha256'),k.title,k.file_name,k.source,k.folder_path),0,strftime('%Y-%m-%dT%H:%M:%fZ','now')
 FROM knowledges k WHERE k.id=NEW.scope_id AND k.deleted_at IS NULL
 ON CONFLICT(entry_id) DO UPDATE SET digest=excluded.digest,knowledge_base_id=excluded.knowledge_base_id,
 removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
 END;
CREATE TRIGGER knowhub_personal_clock_update AFTER UPDATE ON task_pending_ops
 WHEN NEW.scope='personal_exact_receipt_v1' AND NEW.op='published'
 AND COALESCE(json_extract(NEW.payload,'$.file_sha256'),'')<>'' BEGIN
 INSERT INTO knowledge_content_clocks
 SELECT 'personal:'||NEW.scope_id,k.knowledge_base_id,
 json_array(json_extract(NEW.payload,'$.file_sha256'),k.title,k.file_name,k.source,k.folder_path),0,strftime('%Y-%m-%dT%H:%M:%fZ','now')
 FROM knowledges k WHERE k.id=NEW.scope_id AND k.deleted_at IS NULL
 ON CONFLICT(entry_id) DO UPDATE SET digest=excluded.digest,knowledge_base_id=excluded.knowledge_base_id,
 removed=excluded.removed,changed_at=excluded.changed_at
 WHERE digest IS NOT excluded.digest OR removed IS NOT excluded.removed
 OR knowledge_base_id IS NOT excluded.knowledge_base_id;
 END;
