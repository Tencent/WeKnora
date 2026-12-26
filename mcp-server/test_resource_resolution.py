import unittest
from unittest import mock

from mcp.server.mcpserver.exceptions import ToolError

from weknora_mcp_server import WeKnoraClient


class ResourceResolutionTest(unittest.TestCase):
    def setUp(self):
        self.client = WeKnoraClient("http://localhost:8080/api/v1", "test-key")

    def test_ambiguous_agent_name_requires_an_id(self):
        agents = {"data": [
            {"id": "agent-1", "name": "Research"},
            {"id": "agent-2", "name": "research"},
        ]}
        with mock.patch.object(self.client, "_request", return_value=agents):
            with self.assertRaisesRegex(ToolError, "matches 2 agents.*Use the id"):
                self.client.resolve_agent_id("RESEARCH")
            self.assertEqual(self.client.resolve_agent_id("agent-2"), "agent-2")

    def test_ambiguous_knowledge_base_name_requires_an_id(self):
        for method in ("list_knowledge_bases", "list_shared_knowledge_bases"):
            with self.subTest(method=method):
                rows = [{"id": "kb-1", "name": "Docs"}, {"id": "kb-2", "name": "docs"}]
                if method == "list_shared_knowledge_bases":
                    rows = [{"knowledge_base": row} for row in rows]
                with mock.patch.object(self.client, "list_knowledge_bases", return_value=[]), \
                     mock.patch.object(self.client, method, return_value={"data": rows}):
                    with self.assertRaisesRegex(ToolError, "matches 2 knowledge bases.*Use the id"):
                        self.client.resolve_kb_id("DOCS")

    def test_repeated_shared_rows_for_the_same_id_are_not_ambiguous(self):
        row = {"knowledge_base": {"id": "kb-1", "name": "Docs"}}
        with mock.patch.object(self.client, "list_knowledge_bases", return_value=[]), \
             mock.patch.object(self.client, "list_shared_knowledge_bases", return_value={"data": [row, row]}):
            self.assertEqual(self.client.resolve_kb_id("docs"), "kb-1")

    def test_owned_knowledge_base_match_precedes_shared_lookup(self):
        owned = {"data": [{"id": "kb-1", "name": "Docs"}]}
        with mock.patch.object(self.client, "list_knowledge_bases", return_value=owned), \
             mock.patch.object(self.client, "list_shared_knowledge_bases") as shared:
            self.assertEqual(self.client.resolve_kb_id("docs"), "kb-1")
            shared.assert_not_called()
