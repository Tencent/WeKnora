"""SQLite parity checks for semantic clocks; uses only an in-memory fixture."""
from pathlib import Path
import sqlite3
import unittest

ROOT = Path(__file__).resolve().parents[2]


class SQLiteContentClockTest(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(':memory:')
        self.db.executescript('''CREATE TABLE knowledges(id TEXT PRIMARY KEY,knowledge_base_id TEXT,
          title TEXT,file_name TEXT,file_hash TEXT,source TEXT,folder_path TEXT DEFAULT '',
          type TEXT DEFAULT 'file',channel TEXT DEFAULT 'web',metadata TEXT DEFAULT '{}',
          custom_metadata TEXT DEFAULT '{}',deleted_at TEXT,parse_status TEXT,description TEXT);
          CREATE TABLE chunks(id TEXT PRIMARY KEY,knowledge_base_id TEXT,content TEXT,
          chunk_type TEXT,deleted_at TEXT,metadata TEXT);
          CREATE TABLE task_pending_ops(id TEXT PRIMARY KEY,scope TEXT,scope_id TEXT,op TEXT,payload TEXT);
          INSERT INTO knowledges(id,knowledge_base_id,title) VALUES('old','a','Historical');''')
        self.original = self.db.execute('SELECT * FROM knowledges').fetchone()
        self.db.executescript((ROOT/'migrations/sqlite/003059_content_change_clocks.up.sql').read_text(encoding='utf8'))

    def tearDown(self):
        self.db.close()

    def time(self, kb='a'):
        row=self.db.execute('SELECT changed_at FROM knowledge_base_content_clocks WHERE knowledge_base_id=?',(kb,)).fetchone()
        return row[0] if row else None

    def test_history_and_derived_updates(self):
        self.assertIsNone(self.time())
        self.assertEqual(self.original,self.db.execute('SELECT * FROM knowledges').fetchone())
        self.db.execute("UPDATE knowledges SET parse_status='processing',description='Generated summary'")
        self.assertIsNone(self.time())
        self.db.execute("UPDATE knowledges SET title='Edited by user'")
        self.assertIsNotNone(self.time())

    def test_move_delete_and_rollback(self):
        self.db.execute("INSERT INTO knowledges(id,knowledge_base_id,file_hash) VALUES('new','a','one')")
        self.assertIsNotNone(self.time())
        self.db.execute("UPDATE knowledges SET knowledge_base_id='b' WHERE id='new'")
        self.assertIsNotNone(self.time('b'))
        self.db.commit()
        before=self.db.execute('SELECT * FROM knowledge_content_clocks ORDER BY entry_id').fetchall()
        self.db.execute("UPDATE knowledges SET file_hash='rolled-back' WHERE id='new'")
        self.db.rollback()
        self.assertEqual(before,self.db.execute('SELECT * FROM knowledge_content_clocks ORDER BY entry_id').fetchall())
        self.db.execute("DELETE FROM knowledges WHERE id='new'")
        self.assertEqual(1,self.db.execute("SELECT removed FROM knowledge_content_clocks WHERE entry_id='knowledge:new'").fetchone()[0])

    def test_manual_content_and_faq(self):
        self.db.execute('''INSERT INTO knowledges(id,knowledge_base_id,type,metadata) VALUES('m','a','manual','{"content":"text"}')''')
        first=self.time()
        self.db.execute('''UPDATE knowledges SET metadata='{"content":"text","version":2}' WHERE id='m' ''')
        self.assertEqual(first,self.time())
        self.db.execute("INSERT INTO chunks(id,knowledge_base_id,content,chunk_type,deleted_at) VALUES('summary','b','Generated','summary',NULL)")
        self.assertIsNone(self.time('b'))
        self.db.execute("INSERT INTO chunks(id,knowledge_base_id,content,chunk_type,deleted_at) VALUES('faq','b','Question and answer','faq',NULL)")
        self.assertIsNotNone(self.time('b'))

    def test_personal_staging_and_published_body_identity(self):
        self.db.execute("INSERT INTO knowledges(id,knowledge_base_id,channel) VALUES('p','a','feishu_personal')")
        self.assertIsNone(self.time())
        self.db.execute('''INSERT INTO task_pending_ops VALUES('r','personal_exact_receipt_v1','p','staging','{"file_sha256":"hash"}')''')
        self.db.execute("UPDATE knowledges SET title='Candidate title' WHERE id='p'")
        self.assertIsNone(self.time())
        self.db.execute("UPDATE task_pending_ops SET op='published' WHERE id='r'")
        published=self.time()
        self.assertIsNotNone(published)
        self.db.execute("UPDATE task_pending_ops SET op='staging' WHERE id='r'")
        self.db.execute("UPDATE task_pending_ops SET op='published' WHERE id='r'")
        self.assertEqual(published,self.time())
        self.db.execute("INSERT INTO knowledges(id,knowledge_base_id,channel) VALUES('hidden','b','feishu_personal')")
        self.db.execute("DELETE FROM knowledges WHERE id='hidden'")
        self.assertIsNone(self.time('b'))

    def test_down_preserves_business_data(self):
        self.db.executescript((ROOT/'migrations/sqlite/003059_content_change_clocks.down.sql').read_text(encoding='utf8'))
        self.assertEqual(self.original,self.db.execute('SELECT * FROM knowledges').fetchone())

    def test_faq_answers_count_but_reindex_configuration_does_not(self):
        self.db.execute('''INSERT INTO chunks(id,knowledge_base_id,content,chunk_type,metadata)
          VALUES('f','a','Q:Question','faq','{"standard_question":"Question","answers":["one"]}')''')
        first=self.time()
        self.db.execute("UPDATE chunks SET content='Q:Question Answers:one' WHERE id='f'")
        self.assertEqual(first,self.time())
        self.db.execute("UPDATE knowledge_base_content_clocks SET changed_at='2000-01-01'")
        self.db.execute('''UPDATE chunks SET metadata='{"standard_question":"Question","answers":["two"]}' WHERE id='f' ''')
        self.assertNotEqual('2000-01-01',self.time())


if __name__ == '__main__':
    unittest.main()
