-- Keep clocks outside knowledges: exact-publication fingerprints bind every
-- stored knowledge column. Adding a column there would invalidate old receipts.
-- Historical timestamps stay NULL. The initial digest is a baseline, not a
-- reconstruction of when the content changed.
CREATE TABLE knowledge_content_clocks (
  entry_id text PRIMARY KEY,
  knowledge_base_id varchar(36) NOT NULL,
  digest text NOT NULL,
  removed boolean NOT NULL DEFAULT false,
  changed_at timestamptz
);
CREATE TABLE knowledge_base_content_clocks (
  knowledge_base_id varchar(36) PRIMARY KEY,
  changed_at timestamptz NOT NULL
);

CREATE FUNCTION knowhub_content_digest(k knowledges) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
 SELECT md5(jsonb_build_array(k.title,k.file_name,CASE WHEN k.type<>'manual' THEN k.file_hash END,k.source,k.folder_path,
   CASE WHEN k.type='manual' THEN k.metadata::jsonb->>'content' END,
   k.custom_metadata::jsonb)::text)
$$;

CREATE FUNCTION knowhub_faq_digest(c chunks) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
 SELECT md5(CASE WHEN c.metadata::jsonb ? 'standard_question' THEN
 jsonb_build_array(c.metadata::jsonb->'standard_question',c.metadata::jsonb->'answers',
 c.metadata::jsonb->'similar_questions',c.metadata::jsonb->'negative_questions')::text
 ELSE c.content END)
$$;

INSERT INTO knowledge_content_clocks(entry_id,knowledge_base_id,digest,removed)
 SELECT 'knowledge:'||id,knowledge_base_id,knowhub_content_digest(k),deleted_at IS NOT NULL
 FROM knowledges k;
INSERT INTO knowledge_content_clocks(entry_id,knowledge_base_id,digest,removed)
 SELECT 'faq:'||id,knowledge_base_id,knowhub_faq_digest(c),deleted_at IS NOT NULL
 FROM chunks c WHERE chunk_type='faq';

CREATE FUNCTION knowhub_record_content_change(entry text,kb varchar,d text,gone boolean)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous knowledge_content_clocks; target text; inserted integer;
BEGIN
 -- Serialize only one logical entry. KB clock locks are always in lexical order
 -- so concurrent moves in opposite directions use the same lock order.
 INSERT INTO knowledge_content_clocks(entry_id,knowledge_base_id,digest,removed)
 VALUES(entry,kb,d,gone) ON CONFLICT DO NOTHING;
 GET DIAGNOSTICS inserted=ROW_COUNT;
 SELECT * INTO previous FROM knowledge_content_clocks WHERE entry_id=entry FOR UPDATE;
 IF inserted=0 AND previous.digest=d AND previous.removed=gone
    AND previous.knowledge_base_id=kb THEN RETURN; END IF;
 UPDATE knowledge_content_clocks SET knowledge_base_id=kb,digest=d,removed=gone,
   changed_at=GREATEST(changed_at,clock_timestamp()) WHERE entry_id=entry;
 FOR target IN SELECT DISTINCT x FROM unnest(ARRAY[previous.knowledge_base_id,kb]) x ORDER BY x LOOP
   INSERT INTO knowledge_base_content_clocks(knowledge_base_id,changed_at)
   VALUES(target,clock_timestamp()) ON CONFLICT(knowledge_base_id) DO UPDATE
   SET changed_at=GREATEST(knowledge_base_content_clocks.changed_at,EXCLUDED.changed_at);
 END LOOP;
END $$;

CREATE FUNCTION knowhub_knowledge_content_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE row_value knowledges;
BEGIN
 IF TG_OP='DELETE' THEN row_value:=OLD; ELSE row_value:=NEW; END IF;
 -- Parsing/summary/Wiki state and generated descriptions are intentionally absent.
 IF TG_OP='UPDATE' AND knowhub_content_digest(NEW)=knowhub_content_digest(OLD)
   AND NEW.knowledge_base_id=OLD.knowledge_base_id
   AND (NEW.deleted_at IS NULL)=(OLD.deleted_at IS NULL) THEN RETURN NEW; END IF;
 -- Personal staging is invisible. Its committed published receipt below is
 -- authoritative for body changes; a later move/rename remains an entry change.
 IF row_value.channel='feishu_personal' THEN
   IF NOT EXISTS (SELECT 1 FROM knowledge_content_clocks
      WHERE entry_id='personal:'||row_value.id) THEN RETURN NULL; END IF;
   IF TG_OP='UPDATE' AND NEW.folder_path IS NOT DISTINCT FROM OLD.folder_path
      AND (NEW.deleted_at IS NULL)=(OLD.deleted_at IS NULL) THEN RETURN NEW; END IF;
 END IF;
 PERFORM knowhub_record_content_change('knowledge:'||row_value.id,row_value.knowledge_base_id,
   knowhub_content_digest(row_value),TG_OP='DELETE' OR row_value.deleted_at IS NOT NULL);
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER knowhub_knowledge_content_clock AFTER INSERT OR UPDATE OR DELETE ON knowledges
FOR EACH ROW EXECUTE FUNCTION knowhub_knowledge_content_change();

CREATE FUNCTION knowhub_faq_content_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE row_value chunks;
BEGIN
 IF TG_OP='DELETE' THEN row_value:=OLD; ELSE row_value:=NEW; END IF;
 IF row_value.chunk_type<>'faq' THEN RETURN NULL; END IF;
 IF TG_OP='UPDATE' AND knowhub_faq_digest(NEW) IS NOT DISTINCT FROM knowhub_faq_digest(OLD)
 AND NEW.knowledge_base_id=OLD.knowledge_base_id
 AND (NEW.deleted_at IS NULL)=(OLD.deleted_at IS NULL) THEN RETURN NEW; END IF;
 PERFORM knowhub_record_content_change('faq:'||row_value.id,row_value.knowledge_base_id,
   knowhub_faq_digest(row_value),TG_OP='DELETE' OR row_value.deleted_at IS NOT NULL);
 RETURN NULL;
END $$;
CREATE TRIGGER knowhub_faq_content_clock AFTER INSERT OR UPDATE OR DELETE ON chunks
FOR EACH ROW EXECUTE FUNCTION knowhub_faq_content_change();

CREATE FUNCTION knowhub_personal_content_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE kb varchar(36); body_hash text;
BEGIN
 IF NEW.scope<>'personal_exact_receipt_v1' OR NEW.op<>'published' THEN RETURN NEW; END IF;
 body_hash:=NEW.payload::jsonb->>'file_sha256';
 IF body_hash IS NULL OR body_hash='' THEN RETURN NEW; END IF;
 SELECT knowledge_base_id,md5(jsonb_build_array(body_hash,title,file_name,source,folder_path)::text)
 INTO kb,body_hash FROM knowledges WHERE id=NEW.scope_id AND deleted_at IS NULL;
 IF kb IS NOT NULL THEN
   PERFORM knowhub_record_content_change('personal:'||NEW.scope_id,kb,body_hash,false);
 END IF;
 RETURN NEW;
END $$;
-- Seed already published body identities without assigning a historical time.
INSERT INTO knowledge_content_clocks(entry_id,knowledge_base_id,digest,removed)
 SELECT 'personal:'||o.scope_id,k.knowledge_base_id,
 md5(jsonb_build_array(o.payload::jsonb->>'file_sha256',k.title,k.file_name,k.source,k.folder_path)::text),false
 FROM task_pending_ops o JOIN knowledges k ON k.id=o.scope_id
 WHERE o.scope='personal_exact_receipt_v1' AND o.op='published'
 AND COALESCE(o.payload::jsonb->>'file_sha256','')<>'' ON CONFLICT DO NOTHING;
CREATE TRIGGER knowhub_personal_content_clock AFTER INSERT OR UPDATE ON task_pending_ops
FOR EACH ROW EXECUTE FUNCTION knowhub_personal_content_change();
