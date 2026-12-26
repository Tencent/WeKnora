import unittest
from unittest import mock

import weknora_mcp_server as server


class ChunkTypeSelectionTest(unittest.TestCase):
    def test_explicit_type_preserves_pagination(self):
        client = server.WeKnoraClient("http://localhost:8080/api/v1", "test-key")
        for value in ("summary", "image_ocr", "table_summary", "parent_text"):
            with self.subTest(value=value), mock.patch.object(client, "_request") as request:
                client.list_chunks("doc-1", page=2, page_size=10, chunk_type=value)
                request.assert_called_once_with("GET", "/chunks/doc-1", params={
                    "page": 2, "page_size": 10, "chunk_type": value,
                })

    def test_default_query_is_unchanged(self):
        client = server.WeKnoraClient("http://localhost:8080/api/v1", "test-key")
        with mock.patch.object(client, "_request") as request:
            client.list_chunks("doc-1")
            request.assert_called_once_with("GET", "/chunks/doc-1", params={"page": 1, "page_size": 20})

    def test_tool_forwards_explicit_type(self):
        with mock.patch.object(server.client, "list_chunks", return_value={"data": []}) as call:
            self.assertEqual(server.list_chunks("doc-1", 2, 10, chunk_type="image_caption"), {"data": []})
            call.assert_called_once_with("doc-1", 2, 10, "image_caption")
