import unittest
from unittest import mock

from mcp.server.mcpserver.exceptions import ToolError

from weknora_mcp_server import WeKnoraClient


class EmptyResourceIDTest(unittest.TestCase):
    def setUp(self):
        self.client = WeKnoraClient("http://localhost:8080/api/v1", "test-key")

    def test_empty_ids_fail_before_http(self):
        calls = [
            lambda value: self.client.get_knowledge_base(value),
            lambda value: self.client.delete_knowledge_base(value),
            lambda value: self.client.get_knowledge(value),
            lambda value: self.client.delete_knowledge(value),
            lambda value: self.client.get_session(value),
            lambda value: self.client.list_chunks(value),
            lambda value: self.client.delete_chunk("doc-1", value),
            lambda value: self.client.wiki_read_page(value, "guides/start"),
            lambda value: self.client.resolve_agent_id(value),
            lambda value: self.client.resolve_kb_id(value),
        ]
        for index, call in enumerate(calls):
            for value in ("", "  "):
                with self.subTest(index=index, value=value), mock.patch.object(self.client, "_request") as request:
                    with self.assertRaisesRegex(ToolError, "resource id must not be empty"):
                        call(value)
                    request.assert_not_called()

    def test_upload_rejects_empty_id_before_reading_a_file(self):
        with mock.patch("weknora_mcp_server.resolve_upload_file_path") as resolve:
            with self.assertRaisesRegex(ToolError, "resource id must not be empty"):
                self.client.create_knowledge_from_file("", "absent.pdf")
            resolve.assert_not_called()

    def test_wiki_slug_encoding_and_valid_ids_remain_unchanged(self):
        with mock.patch.object(self.client, "_request") as request:
            self.client.wiki_read_page("kb-1", "guides/First page")
            request.assert_called_once_with("GET", "/knowledgebase/kb-1/wiki/pages/guides/First%20page")

    def test_valid_chunk_ids_keep_the_request(self):
        with mock.patch.object(self.client, "_request") as request:
            self.client.delete_chunk("doc-1", "chunk-1")
            request.assert_called_once_with("DELETE", "/chunks/doc-1/chunk-1")
