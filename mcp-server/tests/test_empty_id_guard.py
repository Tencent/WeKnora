"""An empty id used to build a path with a trailing slash, which the server
routes to the list/collection handler: the call silently addressed the whole
collection instead of one resource. The guard lives in WeKnoraClient._request,
so it covers every method that interpolates an id."""

import pytest

from weknora_mcp_server import WeKnoraClient


@pytest.mark.parametrize(
    "call",
    [
        lambda c: c.get_knowledge_base(""),
        lambda c: c.delete_knowledge_base(""),
        lambda c: c.get_knowledge(""),
        lambda c: c.delete_knowledge(""),
        lambda c: c.list_chunks(""),
        lambda c: c.get_session(""),
        lambda c: c.delete_session(""),
    ],
)
def test_empty_id_is_rejected_before_the_request(call):
    client = WeKnoraClient("http://example.test/api/v1", "")

    class ExplodingSession:
        def request(self, *args, **kwargs):  # pragma: no cover - must not run
            raise AssertionError("no HTTP request may be made for an empty id")

    client._session_local.session = ExplodingSession()

    with pytest.raises(ValueError) as err:
        call(client)
    assert "empty resource id" in str(err.value)


def test_non_empty_id_still_reaches_the_request(monkeypatch):
    client = WeKnoraClient("http://example.test/api/v1", "")
    seen = []

    def fake_request(method, path, **kwargs):
        seen.append(path)
        return {"success": True}

    monkeypatch.setattr(client, "_request", fake_request)
    client.get_knowledge_base("kb-1")
    assert seen == ["/knowledge-bases/kb-1"]
