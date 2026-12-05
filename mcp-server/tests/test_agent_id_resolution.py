import pytest

from weknora_mcp_server import WeKnoraClient


def test_resolve_agent_id_accepts_non_uuid_agent_id(monkeypatch):
    client = WeKnoraClient("http://example.test/api/v1", "")
    agents = {
        "data": [
            {
                "id": "builtin-wiki-researcher",
                "name": "维基问答",
            }
        ]
    }
    monkeypatch.setattr(client, "_request", lambda *args, **kwargs: agents)

    assert (
        client.resolve_agent_id("builtin-wiki-researcher")
        == "builtin-wiki-researcher"
    )


def test_resolve_agent_id_accepts_agent_name_case_insensitively(monkeypatch):
    client = WeKnoraClient("http://example.test/api/v1", "")
    agents = {
        "data": [
            {
                "id": "builtin-wiki-researcher",
                "name": "Wiki Questioner",
            }
        ]
    }
    monkeypatch.setattr(client, "_request", lambda *args, **kwargs: agents)

    assert client.resolve_agent_id("wiki questioner") == "builtin-wiki-researcher"


def test_resolve_agent_id_prefers_exact_id_over_earlier_name_match(monkeypatch):
    client = WeKnoraClient("http://example.test/api/v1", "")
    agents = {
        "data": [
            {"id": "other-agent", "name": "builtin-wiki-researcher"},
            {"id": "builtin-wiki-researcher", "name": "Wiki Questioner"},
        ]
    }
    monkeypatch.setattr(client, "_request", lambda *args, **kwargs: agents)

    assert client.resolve_agent_id("builtin-wiki-researcher") == "builtin-wiki-researcher"


def test_resolve_agent_id_rejects_ambiguous_name(monkeypatch):
    """Two agents can share a display name; picking the first would run the
    chat against an arbitrary agent's model, knowledge bases and prompt."""
    client = WeKnoraClient("http://example.test/api/v1", "")

    def fake_request(method, path, **kwargs):
        assert path == "/agents"
        return {
            "success": True,
            "data": [
                {"id": "agent-1", "name": "Helper"},
                {"id": "agent-2", "name": "helper"},
            ],
        }

    monkeypatch.setattr(client, "_request", fake_request)

    with pytest.raises(ValueError) as err:
        client.resolve_agent_id("helper")
    message = str(err.value)
    assert "2 agents" in message
    assert "agent-1" in message and "agent-2" in message


def test_resolve_agent_id_exact_id_still_wins(monkeypatch):
    client = WeKnoraClient("http://example.test/api/v1", "")

    def fake_request(method, path, **kwargs):
        assert path == "/agents"
        return {
            "success": True,
            "data": [
                {"id": "agent-1", "name": "Helper"},
                {"id": "agent-2", "name": "Helper"},
            ],
        }

    monkeypatch.setattr(client, "_request", fake_request)

    assert client.resolve_agent_id("agent-2") == "agent-2"
