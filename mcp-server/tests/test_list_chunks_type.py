"""GET /chunks/{id} defaults to text chunks; every other representation
(summary, image_ocr, table_summary, ...) is only reachable by passing
chunk_type. The tool used to hide them."""

import pytest

from weknora_mcp_server import WeKnoraClient


def _client(monkeypatch, seen):
    client = WeKnoraClient("http://example.test/api/v1", "")
    monkeypatch.setattr(
        client,
        "_request",
        lambda method, path, **kw: seen.append((method, path, kw.get("params"))) or {"success": True},
    )
    return client


def test_chunk_type_is_sent_when_requested(monkeypatch):
    seen = []
    client = _client(monkeypatch, seen)
    client.list_chunks("kb-1", page=2, page_size=10, chunk_type="summary")
    assert seen == [("GET", "/chunks/kb-1", {"page": 2, "page_size": 10, "chunk_type": "summary"})]


def test_chunk_type_is_omitted_by_default(monkeypatch):
    seen = []
    client = _client(monkeypatch, seen)
    client.list_chunks("kb-1")
    assert seen == [("GET", "/chunks/kb-1", {"page": 1, "page_size": 20})]
