"""Semantic-clock integration on an isolated PostgreSQL schema, never production."""
import os
from pathlib import Path
import unittest
import uuid

import psycopg

ROOT = Path(__file__).resolve().parents[2]


class ContentClockTest(unittest.TestCase):
    def setUp(self):
        self.db = psycopg.connect(os.environ['CONTENT_CLOCK_TEST_DSN'], autocommit=True)
        self.schema = 'clock_test_' + uuid.uuid4().hex
        self.db.execute(f'CREATE SCHEMA {self.schema}')
        self.db.execute(f'SET search_path TO {self.schema}')
        self.db.execute('''CREATE TABLE knowledges (
          id varchar(36) PRIMARY KEY, knowledge_base_id varchar(36), title text,
          file_name text, file_hash text, source text, folder_path text DEFAULT '',
          type text DEFAULT 'file', channel text DEFAULT 'web', metadata jsonb DEFAULT '{}',
          custom_metadata jsonb DEFAULT '{}', deleted_at timestamptz,
          updated_at timestamptz DEFAULT now(), parse_status text, description text);
          CREATE TABLE chunks (id text PRIMARY KEY,knowledge_base_id varchar(36),
          content text,chunk_type text,deleted_at timestamptz,metadata jsonb);
          CREATE TABLE task_pending_ops (id text PRIMARY KEY,scope text,scope_id text,
          op text,payload jsonb);''')
        self.db.execute("INSERT INTO knowledges(id,knowledge_base_id,title) VALUES('historical','a','Before instrumentation')")
        self.before = self.db.execute('SELECT to_jsonb(k)::text FROM knowledges k').fetchone()[0]
        self.db.execute((ROOT/'migrations/versioned/003060_content_change_clocks.up.sql').read_text(encoding='utf8'))

    def tearDown(self):
        self.db.execute(f'DROP SCHEMA {self.schema} CASCADE')
        self.db.close()

    def time(self, kb='a'):
        row = self.db.execute('SELECT changed_at FROM knowledge_base_content_clocks WHERE knowledge_base_id=%s',(kb,)).fetchone()
        return row[0] if row else None

    def test_unknown_history_and_signed_rows_are_preserved(self):
        self.assertIsNone(self.time())
        self.assertEqual(self.before,self.db.execute('SELECT to_jsonb(k)::text FROM knowledges k').fetchone()[0])
        self.db.execute("UPDATE knowledges SET parse_status='completed',description='Generated summary',updated_at=now()")
        self.assertIsNone(self.time())

    def test_content_config_move_delete_and_rollback(self):
        self.db.execute("INSERT INTO knowledges(id,knowledge_base_id,file_hash) VALUES('new','a','one')")
        created = self.time()
        self.assertIsNotNone(created)
        self.db.execute("UPDATE knowledges SET parse_status='processing',description='Wiki/summary',updated_at=now() WHERE id='new'")
        self.assertEqual(created,self.time())
        self.db.execute("UPDATE knowledges SET file_hash='two' WHERE id='new'")
        updated = self.time()
        self.assertGreater(updated,created)
        self.db.execute('BEGIN')
        self.db.execute("UPDATE knowledges SET file_hash='rolled-back' WHERE id='new'")
        self.db.execute('ROLLBACK')
        self.assertEqual(updated,self.time())
        self.db.execute("UPDATE knowledges SET knowledge_base_id='b',folder_path='Docs' WHERE id='new'")
        self.assertGreater(self.time(),updated)
        self.assertIsNotNone(self.time('b'))
        moved=self.time('b')
        self.db.execute("UPDATE knowledges SET deleted_at=now() WHERE id='new'")
        self.assertGreater(self.time('b'),moved)

    def test_manual_mcp_and_faq_changes_exclude_derived_chunks(self):
        self.db.execute('''INSERT INTO knowledges(id,knowledge_base_id,type,metadata)
          VALUES('manual','a','manual','{"content":"one","version":1}')''')
        first=self.time()
        self.db.execute('''UPDATE knowledges SET metadata='{"content":"one","version":2,"updated_at":"later"}' WHERE id='manual' ''')
        self.assertEqual(first,self.time())
        self.db.execute('''UPDATE knowledges SET metadata='{"content":"two","version":3}' WHERE id='manual' ''')
        self.assertGreater(self.time(),first)
        first=self.time()
        self.db.execute("INSERT INTO chunks(id,knowledge_base_id,content,chunk_type,deleted_at) VALUES('derived','a','Generated summary','summary',NULL)")
        self.assertEqual(first,self.time())
        self.db.execute("INSERT INTO chunks(id,knowledge_base_id,content,chunk_type,deleted_at) VALUES('faq','a','Q: A','faq',NULL)")
        self.assertGreater(self.time(),first)

    def test_personal_publication_same_body_and_staging(self):
        self.db.execute("INSERT INTO knowledges(id,knowledge_base_id,channel) VALUES('personal','a','feishu_personal')")
        self.assertIsNone(self.time())
        self.db.execute('''INSERT INTO task_pending_ops VALUES('receipt','personal_exact_receipt_v1','personal','staging','{"file_sha256":"one"}')''')
        self.assertIsNone(self.time())
        self.db.execute("UPDATE task_pending_ops SET op='published' WHERE id='receipt'")
        published=self.time()
        self.assertIsNotNone(published)
        self.db.execute("UPDATE task_pending_ops SET op='staging' WHERE id='receipt'")
        self.db.execute("UPDATE task_pending_ops SET op='published' WHERE id='receipt'")
        self.assertEqual(published,self.time())
        self.db.execute('''UPDATE task_pending_ops SET payload='{"file_sha256":"two"}' WHERE id='receipt' ''')
        self.assertGreater(self.time(),published)

    def test_down_is_additive_and_preserves_business_rows(self):
        self.db.execute((ROOT/'migrations/versioned/003060_content_change_clocks.down.sql').read_text(encoding='utf8'))
        self.assertEqual(self.before,self.db.execute('SELECT to_jsonb(k)::text FROM knowledges k').fetchone()[0])

    def test_faq_answers_count_but_reindex_configuration_does_not(self):
        self.db.execute('''INSERT INTO chunks(id,knowledge_base_id,content,chunk_type,metadata)
          VALUES('f','a','Q:Question','faq','{"standard_question":"Question","answers":["one"]}')''')
        first=self.time()
        self.db.execute("UPDATE chunks SET content='Q:Question Answers:one' WHERE id='f'")
        self.assertEqual(first,self.time())
        self.db.execute('''UPDATE chunks SET metadata='{"standard_question":"Question","answers":["two"]}' WHERE id='f' ''')
        self.assertGreater(self.time(),first)


if __name__ == '__main__':
    unittest.main()
