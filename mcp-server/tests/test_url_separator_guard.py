"""An id that carries '?' or '#' cuts the request path short: everything after
the separator is parsed as the query or fragment, so the call addresses a
different resource than the caller named - with no error."""

import pytest

from weknora_mcp_server import WeKnoraClient


@pytest.mark.parametrize("bad_id", ["kb-1?page_size=1000", "kb-1#frag"])
@pytest.mark.parametrize(
    "call",
    [
        lambda c, i: c.get_knowledge_base(i),
        lambda c, i: c.delete_knowledge_base(i),
        lambda c, i: c.get_knowledge(i),
        lambda c, i: c.delete_knowledge(i),
    ],
)
def test_id_with_url_separator_is_rejected(call, bad_id):
    client = WeKnoraClient("http://example.test/api/v1", "")

    class ExplodingSession:
        def request(self, *args, **kwargs):  # pragma: no cover - must not run
            raise AssertionError("no HTTP request may be made")

    client._session_local.session = ExplodingSession()

    with pytest.raises(ValueError) as err:
        call(client, bad_id)
    assert "URL separator" in str(err.value)


def test_wiki_slug_still_reaches_the_request(monkeypatch):
    """Wiki slugs are quoted with safe='/', so a slash is legitimate and a
    '?' inside a page name arrives percent-encoded."""
    client = WeKnoraClient("http://example.test/api/v1", "")
    seen = []

    monkeypatch.setattr(
        client, "_request", lambda method, path, **kw: seen.append(path) or {"success": True}
    )
    client.wiki_read_page("kb-1", "guides/how to?")
    assert seen == ["/knowledgebase/kb-1/wiki/pages/guides/how%20to%3F"]
