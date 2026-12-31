#!/usr/bin/env python3
"""
WeKnora MCP Server

A Model Context Protocol server that provides access to the WeKnora knowledge management API.
"""

import argparse
import asyncio
import functools
import json
import logging
import os
import re
import secrets
import sys
import threading
from typing import Any, Dict, Iterator
from urllib.parse import quote

import urllib3
import requests
from mcp.server import MCPServer
from mcp.server.mcpserver.exceptions import ToolError
from requests.exceptions import RequestException
from upload_paths import resolve_upload_file_path, set_active_transport

# Set up logging configuration for the MCP server
logging.basicConfig(level=logging.INFO)
logger = logging.getLogger(__name__)

# Configuration - Load from environment variables with defaults
WEKNORA_BASE_URL = os.getenv("WEKNORA_BASE_URL", "http://localhost:8080/api/v1")
WEKNORA_API_KEY = os.getenv("WEKNORA_API_KEY", "")
# Chat SSE read timeout in seconds. LLM responses can be slow; default 300s.
try:
    WEKNORA_CHAT_TIMEOUT = int(os.getenv("WEKNORA_CHAT_TIMEOUT", "300"))
except ValueError:
    logger.warning("WEKNORA_CHAT_TIMEOUT is not a valid integer; falling back to 300s.")
    WEKNORA_CHAT_TIMEOUT = 300

# Timeout in seconds for the non-chat API requests (CRUD, search, uploads).
# Without it requests waits forever, so a hung backend blocks the calling
# tool indefinitely. Default 300s, matching the chat read timeout.
try:
    WEKNORA_API_TIMEOUT = int(os.getenv("WEKNORA_API_TIMEOUT", "300"))
except ValueError:
    logger.warning("WEKNORA_API_TIMEOUT is not a valid integer; falling back to 300s.")
    WEKNORA_API_TIMEOUT = 300

# Bound the data accumulated while waiting for an SSE event's blank line.
MAX_SSE_EVENT_BYTES = 8 * 1024 * 1024

# Network transport defaults kept for backward compatibility with pre-2.x deployments.
SSE_MESSAGE_PATH = "/sse/messages/"
STREAMABLE_HTTP_STATELESS = True


def network_transport_auth_token() -> str:
    """Shared secret clients must present for SSE/HTTP transports."""
    return os.getenv("MCP_SERVER_AUTH_TOKEN", "").strip()


def require_network_transport_auth(transport: str) -> str:
    """SSE/HTTP must not start without a configured auth token."""
    token = network_transport_auth_token()
    if transport in ("sse", "http") and not token:
        logger.error(
            "MCP_SERVER_AUTH_TOKEN is required for %s transport. "
            "Set a strong shared secret; clients must send "
            "Authorization: Bearer <token> or X-MCP-Auth-Token.",
            transport,
        )
        sys.exit(1)
    return token


class MCPAuthMiddleware:
    """ASGI middleware that gates network MCP transports behind a shared secret."""

    def __init__(self, app, token: str):
        self.app = app
        self.token = token

    async def __call__(self, scope, receive, send):
        if scope.get("type") != "http":
            await self.app(scope, receive, send)
            return

        headers = {
            k.decode("latin-1").lower(): v.decode("latin-1")
            for k, v in scope.get("headers", [])
        }
        provided = ""
        auth = headers.get("authorization", "")
        if auth.lower().startswith("bearer "):
            provided = auth[7:].strip()
        elif "x-mcp-auth-token" in headers:
            provided = headers["x-mcp-auth-token"]

        if not provided or not secrets.compare_digest(provided, self.token):
            body = b'{"error":"unauthorized"}'
            await send(
                {
                    "type": "http.response.start",
                    "status": 401,
                    "headers": [[b"content-type", b"application/json"]],
                }
            )
            await send({"type": "http.response.body", "body": body})
            return

        await self.app(scope, receive, send)


def _normalize_kb_entries(resp: object) -> list[Dict]:
    """Flatten owned and shared knowledge-base list API responses.

    GET /knowledge-bases returns ``data: [{id, name, ...}, ...]`` (see
    KnowledgeBaseHandler.buildKBListResponse).

    GET /shared-knowledge-bases returns ``data: [{knowledge_base: {id, name,
    ...}, share_id, ...}, ...]`` (see organization handler sharedKBRow).
    """
    data = resp.get("data", resp) if isinstance(resp, dict) else resp
    if isinstance(data, dict):
        data = data.get("list", data.get("items", []))
    out: list[Dict] = []
    for item in (data or []):
        if not isinstance(item, dict):
            continue
        nested = item.get("knowledge_base")
        if isinstance(nested, dict) and nested.get("id"):
            out.append(nested)
        elif item.get("id"):
            out.append(item)
    return out


def _iter_sse_lines(response: requests.Response) -> Iterator[bytes]:
    """Split SSE lines without treating a CRLF split across chunks as two breaks."""
    pending = bytearray()
    skip_lf = False
    for chunk in response.iter_content(chunk_size=512):
        if not chunk:
            continue
        if skip_lf and chunk.startswith(b"\n"):
            chunk = chunk[1:]
        # Emit bare CR immediately. If the next chunk starts with LF, it
        # belongs to this same line ending.
        skip_lf = chunk.endswith(b"\r")
        for part in chunk.splitlines(keepends=True):
            if part.endswith((b"\r", b"\n")):
                pending.extend(part.rstrip(b"\r\n"))
                yield bytes(pending)
                pending.clear()
            else:
                pending.extend(part)
    if pending:
        yield bytes(pending)


class WeKnoraClient:
    """Client for interacting with WeKnora API"""

    def __init__(self, base_url: str, api_key: str):
        """Initialize the WeKnora API client with base URL and authentication"""
        self.base_url = base_url.rstrip("/")
        self.api_key = api_key
        # SSL verification: enabled by default. Set WEKNORA_VERIFY_SSL=false to disable
        # (e.g. for self-signed certs in dev environments — NOT recommended for production).
        self.verify_ssl = os.getenv("WEKNORA_VERIFY_SSL", "true").lower() != "false"
        if not self.verify_ssl:
            logger.warning(
                "SSL certificate verification is DISABLED (WEKNORA_VERIFY_SSL=false). "
                "This is insecure and should not be used in production."
            )
            urllib3.disable_warnings(urllib3.exceptions.InsecureRequestWarning)
        # MCP 2.x runs sync @mcp.tool() handlers on worker threads; use a
        # thread-local Session because requests.Session is not thread-safe.
        self._session_local = threading.local()

    def _new_session(self) -> requests.Session:
        session = requests.Session()
        session.verify = self.verify_ssl
        session.headers.update(
            {
                "X-API-Key": self.api_key,
                "Content-Type": "application/json",
            }
        )
        return session

    @property
    def session(self) -> requests.Session:
        if not getattr(self._session_local, "session", None):
            self._session_local.session = self._new_session()
        return self._session_local.session

    @staticmethod
    def _require_id_or_name(value: str) -> None:
        if not value.strip():
            raise ToolError("resource id must not be empty")

    @staticmethod
    def _path_segment(value: str) -> str:
        # quote() leaves dot segments intact. Reject them before an HTTP
        # client or proxy can normalize the path.
        if (
            not value.strip()
            or value in (".", "..")
            or re.search(r"[/\\\x00-\x1f\x7f]", value)
        ):
            raise ToolError("invalid path segment")
        return quote(value, safe="")

    @classmethod
    def _resource_id(cls, value: str) -> str:
        cls._require_id_or_name(value)
        if any(char in value for char in "?#%"):
            raise ToolError("invalid resource id")
        return cls._path_segment(value)

    def _request(self, method: str, endpoint: str, **kwargs) -> Dict[str, Any]:
        """Make a request to the WeKnora API

        Args:
            method: HTTP method (GET, POST, PUT, DELETE)
            endpoint: API endpoint path
            **kwargs: Additional arguments to pass to requests

        Returns:
            JSON response as dictionary
        """
        url = f"{self.base_url}{endpoint}"
        # Bound the wait like the chat SSE path does; an explicit timeout
        # passed by the caller still wins.
        kwargs.setdefault("timeout", WEKNORA_API_TIMEOUT)
        try:
            # Execute HTTP request with the specified method
            response = self.session.request(method, url, **kwargs)
            # Raise exception for HTTP error status codes (4xx, 5xx)
            response.raise_for_status()
            # Parse and return JSON response
            return response.json()
        except RequestException as e:
            logger.error(f"API request failed: {e}")
            raise

    # Tenant Management - Methods for managing multi-tenant configurations
    def create_tenant(
        self, name: str, description: str, business: str, retriever_engines: Dict
    ) -> Dict:
        """Create a new tenant with specified configuration"""
        data = {
            "name": name,
            "description": description,
            "business": business,
            "retriever_engines": retriever_engines,  # Configuration for search engines
        }
        return self._request("POST", "/tenants", json=data)

    def get_tenant(self, tenant_id: str) -> Dict:
        """Get tenant information"""
        return self._request("GET", f"/tenants/{self._resource_id(tenant_id)}")

    def list_tenants(self) -> Dict:
        """List all tenants"""
        return self._request("GET", "/tenants")

    # Knowledge Base Management - Methods for managing knowledge bases
    def create_knowledge_base(self, name: str, description: str, config: Dict) -> Dict:
        """Create a new knowledge base with chunking and model configuration"""
        data = {
            "name": name,
            "description": description,
            **config,  # Merge additional configuration (chunking, models, etc.)
        }
        return self._request("POST", "/knowledge-bases", json=data)

    def list_knowledge_bases(self) -> Dict:
        """List all knowledge bases"""
        return self._request("GET", "/knowledge-bases")

    def list_shared_knowledge_bases(self) -> Dict:
        """List knowledge bases shared from other workspaces"""
        return self._request("GET", "/shared-knowledge-bases")

    def get_knowledge_base(self, kb_id: str) -> Dict:
        """Get knowledge base details"""
        return self._request("GET", f"/knowledge-bases/{self._resource_id(kb_id)}")

    def update_knowledge_base(self, kb_id: str, updates: Dict) -> Dict:
        """Update knowledge base"""
        return self._request("PUT", f"/knowledge-bases/{self._resource_id(kb_id)}", json=updates)

    def delete_knowledge_base(self, kb_id: str) -> Dict:
        """Delete knowledge base"""
        return self._request("DELETE", f"/knowledge-bases/{self._resource_id(kb_id)}")

    # ── UUID pattern (8-4-4-4-12 hex) ──────────────────────────────────────
    _UUID_RE = re.compile(
        r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
        re.IGNORECASE,
    )

    def resolve_agent_id(self, agent_id_or_name: str) -> str:
        """Resolve an agent ID or name to its canonical ID.

        If *agent_id_or_name* is already a UUID it is returned unchanged.
        Otherwise an exact ``id`` match takes precedence over the first
        case-insensitive ``name`` match.
        Raises ValueError when no match is found.
        """
        self._require_id_or_name(agent_id_or_name)
        if self._UUID_RE.match(agent_id_or_name):
            return agent_id_or_name
        resp = self._request("GET", "/agents")
        agents = resp.get("data", resp) if isinstance(resp, dict) else resp
        if isinstance(agents, dict):
            agents = agents.get("list", agents.get("items", []))
        needle = agent_id_or_name.lower()
        name_match = None
        for agent in (agents or []):
            if not isinstance(agent, dict):
                continue
            if agent.get("id") == agent_id_or_name:
                return agent["id"]
            if name_match is None and agent.get("name", "").lower() == needle:
                name_match = agent["id"]
        if name_match is not None:
            return name_match
        raise ValueError(
            f"Agent {agent_id_or_name!r} not found. "
            "Use list_agents to see available agent IDs and names."
        )

    def resolve_kb_id(self, kb_id_or_name: str) -> str:
        """Resolve a knowledge base name to its UUID if needed.

        If *kb_id_or_name* is already a UUID it is returned unchanged.
        Otherwise all knowledge bases are listed and the first one whose
        ``name`` matches (case-insensitive) is returned.
        Raises ValueError when no match is found.
        """
        self._require_id_or_name(kb_id_or_name)
        if self._UUID_RE.match(kb_id_or_name):
            return kb_id_or_name
        # Search own + shared knowledge bases for a name match
        needle = kb_id_or_name.lower()
        for source in (self.list_knowledge_bases, self.list_shared_knowledge_bases):
            for kb in _normalize_kb_entries(source()):
                if kb.get("name", "").lower() == needle:
                    return kb["id"]
        raise ValueError(
            f"Knowledge base {kb_id_or_name!r} not found. "
            "Use list_knowledge_bases or list_shared_knowledge_bases to see available IDs and names."
        )

    def hybrid_search(self, kb_id: str, query: str, config: Dict) -> Dict:
        """Perform hybrid search combining vector and keyword search"""
        data = {
            "query_text": query,
            **config,  # Include thresholds and match count
        }
        return self._request(
            "POST", f"/knowledge-bases/{self._resource_id(kb_id)}/hybrid-search", json=data
        )

    # Knowledge Management - Methods for creating and managing knowledge entries
    def create_knowledge_from_file(
        self,
        kb_id: str,
        file_path: str,
        enable_multimodel: bool | None = None,
        file_name: str = "",
    ) -> Dict:
        """Create knowledge from a local file with optional multimodal processing.

        ``file_name`` may be a path-qualified name (``docs/spec/design.pdf``);
        the backend splits it into ``folder_path`` + display name.
        """
        kb_id = self._resource_id(kb_id)
        safe_path = resolve_upload_file_path(file_path)
        with open(safe_path, "rb") as f:
            files = {"file": f}
            data = {}
            if enable_multimodel is not None:
                data["enable_multimodel"] = str(enable_multimodel).lower()
            if file_name:
                data["fileName"] = file_name
            # Temporarily remove Content-Type header for multipart/form-data request
            # (requests will set it automatically with boundary)
            headers = self.session.headers.copy()
            del headers["Content-Type"]
            # Use requests.post directly instead of session to avoid header conflicts
            response = requests.post(
                f"{self.base_url}/knowledge-bases/{kb_id}/knowledge/file",
                headers=headers,
                files=files,
                data=data,
                verify=self.verify_ssl,
                timeout=WEKNORA_API_TIMEOUT,
            )
            response.raise_for_status()
            return response.json()

    def create_knowledge_from_url(
        self, kb_id: str, url: str, enable_multimodel: bool | None = None
    ) -> Dict:
        """Create knowledge from a web URL with optional multimodal processing"""
        data: Dict[str, Any] = {"url": url}
        if enable_multimodel is not None:
            data["enable_multimodel"] = enable_multimodel
        return self._request(
            "POST", f"/knowledge-bases/{self._resource_id(kb_id)}/knowledge/url", json=data
        )

    def create_knowledge_from_text(
        self,
        kb_id: str,
        title: str,
        content: str,
        tag_ids: list[str] | None = None,
        status: str = "publish",
    ) -> Dict:
        """Create a knowledge entry from raw Markdown text (manual knowledge).

        ``status`` defaults to ``"publish"`` so the entry is chunked, embedded
        and made searchable immediately, which suits API/MCP callers that have
        no UI to publish drafts. Pass ``"draft"`` to save without indexing.
        """
        data = {
            "title": title,
            "content": content,
            "status": status,
        }
        if tag_ids:
            data["tag_ids"] = tag_ids
        return self._request(
            "POST", f"/knowledge-bases/{self._resource_id(kb_id)}/knowledge/manual", json=data
        )

    def update_knowledge_from_text(
        self,
        knowledge_id: str,
        content: str,
        title: str = "",
        status: str = "publish",
    ) -> Dict:
        """Update an existing manual Markdown knowledge entry.

        An empty ``title`` keeps the current title. ``status`` defaults to
        ``"publish"`` so the updated content is re-indexed immediately; pass
        ``"draft"`` to save it without indexing.
        """
        data = {
            "title": title,
            "content": content,
            "status": status,
        }
        return self._request("PUT", f"/knowledge/manual/{self._resource_id(knowledge_id)}", json=data)

    def list_knowledge(
        self,
        kb_id: str,
        page: int = 1,
        page_size: int = 20,
        folder_path: str | None = None,
        folder_scope: str = "",
    ) -> Dict:
        """List knowledge in a knowledge base.

        ``folder_path`` filters to one folder (empty string = root).
        Use ``folder_scope="subtree"`` (or "all") to include descendants.
        """
        params = {"page": page, "page_size": page_size}
        if folder_path is not None:
            params["folder_path"] = folder_path
        if folder_path is not None and folder_scope in ("all", "subtree"):
            params["folder_recursive"] = "true"
        return self._request(
            "GET", f"/knowledge-bases/{self._resource_id(kb_id)}/knowledge", params=params
        )

    def get_knowledge(self, knowledge_id: str) -> Dict:
        """Get knowledge details"""
        return self._request("GET", f"/knowledge/{self._resource_id(knowledge_id)}")

    def delete_knowledge(self, knowledge_id: str) -> Dict:
        """Delete knowledge"""
        return self._request("DELETE", f"/knowledge/{self._resource_id(knowledge_id)}")

    # Model Management - Methods for managing AI models (LLM, Embedding, Rerank)
    def create_model(
        self,
        name: str,
        model_type: str,
        source: str,
        description: str,
        parameters: Dict,
        is_default: bool = False,
    ) -> Dict:
        """Create a new AI model configuration"""
        data = {
            "name": name,
            "type": model_type,  # KnowledgeQA, Embedding, or Rerank
            "source": source,  # local, openai, etc.
            "description": description,
            "parameters": parameters,  # API keys, base URLs, etc.
            "is_default": is_default,  # Set as default model for this type
        }
        return self._request("POST", "/models", json=data)

    def list_models(self) -> Dict:
        """List all models"""
        return self._request("GET", "/models")

    def get_model(self, model_id: str) -> Dict:
        """Get model details"""
        return self._request("GET", f"/models/{self._resource_id(model_id)}")

    # Session Management - Methods for managing chat sessions
    def create_session(
        self,
        kb_id: str | None = None,
        max_rounds: int = 5,
        enable_rewrite: bool = True,
        fallback_response: str = "Sorry, I cannot answer this question.",
        summary_model_id: str = "",
        title: str = "",
        description: str = "",
    ) -> Dict:
        """Create a session, retaining the legacy payload when a KB is supplied."""
        data: Dict[str, Any] = {}
        if kb_id is not None:
            data["knowledge_base_id"] = kb_id
            data["session_strategy"] = {
                "max_rounds": max_rounds,
                "enable_rewrite": enable_rewrite,
                "fallback_strategy": "FIXED_RESPONSE",
                "fallback_response": fallback_response,
                "embedding_top_k": 10,
                "keyword_threshold": 0.5,
                "vector_threshold": 0.7,
                "summary_model_id": summary_model_id,
            }
        if title:
            data["title"] = title
        if description:
            data["description"] = description
        return self._request("POST", "/sessions", json=data)

    def get_session(self, session_id: str) -> Dict:
        """Get session details"""
        return self._request("GET", f"/sessions/{self._resource_id(session_id)}")

    def list_sessions(self, page: int = 1, page_size: int = 20) -> Dict:
        """List sessions"""
        params = {"page": page, "page_size": page_size}
        return self._request("GET", "/sessions", params=params)

    def delete_session(self, session_id: str) -> Dict:
        """Delete session"""
        return self._request("DELETE", f"/sessions/{self._resource_id(session_id)}")

    # Chat Functionality - Methods for conversational interactions
    def _consume_sse_stream(self, url: str, body: Dict[str, Any]) -> Dict:
        """POST to *url* with *body*, consume the SSE stream, and return the assembled result.

        Centralised helper used by both chat() and agent_chat().
        Timeout: (10s connect, WEKNORA_CHAT_TIMEOUT read) — configurable via env var.
        
        Server-Sent Events (SSE) stream format:
          data: {"response_type": "answer", "content": "..."}
          data: {"response_type": "references", "knowledge_references": [...]}
          data: {"response_type": "complete"}
          data: {"response_type": "stop", "done": true}
        
        A blank line ends each event; multiple data lines are joined with newlines.
        We accumulate answer chunks and extract references, returning them as a dict.
        """
        try:
            # POST with stream=True to receive server-sent events incrementally
            # Timeout: 10s to establish connection, WEKNORA_CHAT_TIMEOUT for reading response
            response = self.session.post(
                url, json=body, stream=True,
                timeout=(10, WEKNORA_CHAT_TIMEOUT),
            )

            answer_chunks: list = []
            references: list = []
            debug_events: list = []
            data_lines: list[str] = []
            event_bytes = 0

            # Use context manager to ensure the connection is returned to the pool
            # even when breaking early on a 'complete' event.
            with response:
                response.raise_for_status()
                first_line = True
                for line in _iter_sse_lines(response):
                    raw_line = line.decode("utf-8")
                    if first_line:
                        # SSE ignores exactly one BOM at the start of the stream.
                        raw_line = raw_line.removeprefix("\ufeff")
                        first_line = False
                    if raw_line:
                        field, _, value = raw_line.partition(":")
                        if field == "data":
                            # SSE removes at most one leading space from a value.
                            if value.startswith(" "):
                                value = value[1:]
                            event_bytes += len(value.encode("utf-8")) + 1
                            if event_bytes > MAX_SSE_EVENT_BYTES:
                                raise RequestException(
                                    f"SSE event exceeds {MAX_SSE_EVENT_BYTES} bytes"
                                )
                            data_lines.append(value)
                        continue
                    # Dispatch only at the blank-line boundary. Incomplete data
                    # at EOF is discarded, as required by the SSE protocol.
                    if not data_lines:
                        continue
                    payload = "\n".join(data_lines)
                    data_lines = []
                    event_bytes = 0
                    try:
                        event_data = json.loads(payload)
                    except json.JSONDecodeError:
                        continue

                    response_type = event_data.get("response_type", "")
                    debug_events.append({"type": response_type, "content": event_data.get("content", "")[:80]})

                    # Parse different SSE event types: answer chunks, references, errors, completion
                    if response_type == "answer":
                        chunk = event_data.get("content", "")
                        if chunk:
                            answer_chunks.append(chunk)
                    elif response_type == "references":
                        references = event_data.get("knowledge_references") or []
                    elif response_type == "error":
                        raise RequestException(
                            f"Server error: {event_data.get('content', 'unknown error')}"
                        )
                    elif response_type in ("complete", "stop"):
                        metadata = event_data.get("data")
                        final = metadata.get("final_content") if isinstance(metadata, dict) else None
                        result = {
                            "answer": final if response_type == "complete" and isinstance(final, str) and final else "".join(answer_chunks),
                            "references": references,
                            "_debug_events": debug_events,
                        }
                        if response_type == "stop":
                            result["stopped"] = True
                        else:
                            # A complete event can end only the current stream
                            # while the run is still waiting on a human prompt.
                            data = event_data.get("data")
                            if isinstance(data, dict) and data.get("suspended"):
                                result["suspended"] = data["suspended"]
                        return result

            raise RequestException("SSE stream ended before complete event")
        except RequestException as e:
            logger.error(f"SSE stream request failed ({url}): {e}")
            raise

    def chat(
        self,
        session_id: str,
        query: str,
        knowledge_base_ids: list = None,
        web_search_enabled: bool = False,
    ) -> Dict:
        """Send a message to the RAG pipeline (knowledge-chat) and return the assembled answer.

        Provide *knowledge_base_ids* (UUID or name) so the backend can retrieve
        relevant chunks before summarising with the LLM.
        For agentic tool-calling use agent_chat() instead.
        """
        url = f"{self.base_url}/knowledge-chat/{self._resource_id(session_id)}"
        body: Dict[str, Any] = {"query": query, "channel": "api"}
        if knowledge_base_ids:
            body["knowledge_base_ids"] = knowledge_base_ids
        if web_search_enabled:
            body["web_search_enabled"] = True
        result = self._consume_sse_stream(url, body)
        result["session_id"] = session_id
        return result

    def agent_chat(
        self,
        session_id: str,
        query: str,
        agent_id: str,
        knowledge_base_ids: list = None,
        web_search_enabled: bool = False,
    ) -> Dict:
        """Send a message to the agentic pipeline (agent-chat) and return the assembled answer.

        *agent_id* is required — the backend uses the CustomAgent config for
        tool selection (e.g. search_knowledge, web_search, query_table).
        The agent autonomously decides which knowledge bases to query;
        pass *knowledge_base_ids* to override or supplement the agent's default KBs.
        """
        url = f"{self.base_url}/agent-chat/{self._resource_id(session_id)}"
        body: Dict[str, Any] = {"query": query, "agent_id": agent_id, "channel": "api"}
        if knowledge_base_ids:
            body["knowledge_base_ids"] = knowledge_base_ids
        if web_search_enabled:
            body["web_search_enabled"] = True
        result = self._consume_sse_stream(url, body)
        result["session_id"] = session_id
        return result

    def list_agents(self, page: int = 1, page_size: int = 50) -> Dict:
        """List all custom agents available to the current tenant."""
        return self._request("GET", "/agents", params={"page": page, "page_size": page_size})

    def get_agent(self, agent_id: str) -> Dict:
        """Get full config of a single agent by UUID."""
        return self._request("GET", f"/agents/{self._resource_id(agent_id)}")

    # Chunk Management - Methods for managing knowledge chunks (text segments)
    def list_chunks(
        self, knowledge_id: str, page: int = 1, page_size: int = 20
    ) -> Dict:
        """List text chunks of a knowledge entry with pagination"""
        params = {"page": page, "page_size": page_size}
        return self._request("GET", f"/chunks/{self._resource_id(knowledge_id)}", params=params)

    def delete_chunk(self, knowledge_id: str, chunk_id: str) -> Dict:
        """Delete a chunk"""
        return self._request("DELETE", f"/chunks/{self._resource_id(knowledge_id)}/{self._resource_id(chunk_id)}")

    # Wiki Read-Only - Methods for querying LLM-generated wiki pages
    def wiki_search(self, kb_id: str, query: str, limit: int = 10) -> Dict:
        """Search wiki pages by full-text query"""
        return self._request(
            "GET",
            f"/knowledgebase/{self._resource_id(kb_id)}/wiki/search",
            params={"q": query, "limit": limit},
        )

    def wiki_read_page(self, kb_id: str, slug: str) -> Dict:
        """Read a wiki page by slug, returns full markdown + metadata + links"""
        encoded_slug = "/".join(self._path_segment(part) for part in slug.split("/"))
        return self._request("GET", f"/knowledgebase/{self._resource_id(kb_id)}/wiki/pages/{encoded_slug}")

    def wiki_index_view(
        self, kb_id: str, limit: int = 50, page_type: str = "", cursor: str = ""
    ) -> Dict:
        """Get a window of wiki directory entries."""
        params = {"limit": limit}
        if page_type:
            params["types"] = page_type
        if cursor:
            params["cursor"] = cursor
        return self._request(
            "GET",
            f"/knowledgebase/{self._resource_id(kb_id)}/wiki/index",
            params=params,
        )

    def wiki_graph(
        self,
        kb_id: str,
        mode: str = "overview",
        center: str = "",
        depth: int = 1,
        limit: int = 500,
        page_types: str = "",
    ) -> Dict:
        """Fetch a slice of the wiki link graph (nodes + directed edges).

        ``mode`` is ``overview`` (top-N by connectivity) or ``ego`` (BFS
        neighborhood of ``center``). Depth is capped at 3 and limit at 2000
        by the REST handler.
        """
        params: Dict[str, object] = {"mode": mode, "depth": depth, "limit": limit}
        if center:
            params["center"] = center
        if page_types:
            params["types"] = page_types
        return self._request(
            "GET",
            f"/knowledgebase/{self._resource_id(kb_id)}/wiki/graph",
            params=params,
        )


# Initialize MCP server instance (mcp 2.x high-level API).
# MCPServer (formerly FastMCP) builds input schemas from function type hints
# and serializes plain return values automatically.
mcp = MCPServer("weknora-server", version="1.1.1")
# Initialize WeKnora API client with configuration
client = WeKnoraClient(WEKNORA_BASE_URL, WEKNORA_API_KEY)


# ---------------------------------------------------------------------------
# Tool registrations
#
# Each tool is a plain function decorated with @mcp.tool(). Parameters are
# declared via type hints (the framework derives the JSON Schema); required
# parameters have no default. Descriptions come from the docstring. Tools
# return dicts/str and the framework handles serialization and error wrapping.
# Blocking network I/O (chat / agent_chat) is offloaded to a thread executor
# so the async event loop is not blocked.
# ---------------------------------------------------------------------------


@mcp.tool()
def create_tenant(
    name: str,
    description: str,
    business: str,
    retriever_engines: dict | None = None,
) -> dict:
    """Create a new tenant in WeKnora."""
    engines = retriever_engines or {
        "engines": [
            {"retriever_type": "keywords", "retriever_engine_type": "postgres"},
            {"retriever_type": "vector", "retriever_engine_type": "postgres"},
        ]
    }
    return client.create_tenant(name, description, business, engines)


@mcp.tool()
def list_tenants() -> dict:
    """List all tenants."""
    return client.list_tenants()


@mcp.tool()
def create_knowledge_base(
    name: str,
    description: str,
    embedding_model_id: str = "",
    summary_model_id: str = "",
) -> dict:
    """Create a new knowledge base."""
    config = {
        "chunking_config": {
            "chunk_size": 1000,
            "chunk_overlap": 200,
            # Same separators and strategy as a KB created in the web UI.
            "separators": ["\n\n", "\n", "。", "！", "？", ";", "；"],
            "strategy": "auto",
        },
        "embedding_model_id": embedding_model_id,
        "summary_model_id": summary_model_id,
    }
    return client.create_knowledge_base(name, description, config)


@mcp.tool()
def list_knowledge_bases() -> dict:
    """List all knowledge bases in the current workspace."""
    return client.list_knowledge_bases()


@mcp.tool()
def list_shared_knowledge_bases() -> dict:
    """List knowledge bases shared from other workspaces."""
    return client.list_shared_knowledge_bases()


@mcp.tool()
def get_knowledge_base(kb_id: str) -> dict:
    """Get knowledge base details."""
    return client.get_knowledge_base(kb_id)


@mcp.tool()
def delete_knowledge_base(kb_id: str) -> dict:
    """Delete a knowledge base."""
    return client.delete_knowledge_base(kb_id)


@mcp.tool()
def hybrid_search(
    kb_id: str,
    query: str,
    vector_threshold: float = 0.5,
    keyword_threshold: float = 0.3,
    match_count: int = 5,
) -> dict:
    """Perform hybrid (vector + keyword) search in a knowledge base.

    kb_id may be a UUID or a knowledge-base name (resolved automatically).
    Use list_knowledge_bases or list_shared_knowledge_bases to discover available knowledge bases.
    """
    config = {
        "vector_threshold": vector_threshold,
        "keyword_threshold": keyword_threshold,
        "match_count": match_count,
    }
    resolved = client.resolve_kb_id(kb_id)
    return client.hybrid_search(resolved, query, config)


@mcp.tool()
def create_knowledge_from_file(
    kb_id: str,
    file_path: str,
    enable_multimodel: bool | None = None,
    file_name: str = "",
) -> dict:
    """Create knowledge from a local file on the server filesystem.

    ``file_name`` is optional. Pass a path-qualified name such as
    ``docs/spec/design.pdf`` to place the entry under a knowledge folder
    (backend splits folder path + display name). Omit it to keep the
    original filename at the knowledge-base root.
    """
    return client.create_knowledge_from_file(
        kb_id, file_path, enable_multimodel, file_name=file_name
    )


@mcp.tool()
def create_knowledge_from_url(
    kb_id: str,
    url: str,
    enable_multimodel: bool | None = None,
) -> dict:
    """Create knowledge from a web URL."""
    return client.create_knowledge_from_url(kb_id, url, enable_multimodel)


@mcp.tool()
def create_knowledge_from_text(
    kb_id: str,
    title: str,
    content: str,
    tag_ids: list[str] | None = None,
    status: str = "publish",
) -> dict:
    """Create a knowledge entry from raw Markdown text.

    Use this when you have the document content directly (e.g. an abstract or
    pasted text) instead of a file path or URL. ``kb_id`` may be a UUID or a
    knowledge-base name (resolved automatically). ``title`` and ``content``
    are required. ``status`` defaults to ``"publish"`` so the entry is indexed
    and searchable immediately; pass ``"draft"`` to save without indexing.
    """
    return client.create_knowledge_from_text(
        client.resolve_kb_id(kb_id), title, content, tag_ids=tag_ids, status=status
    )


@mcp.tool()
def update_knowledge_from_text(
    knowledge_id: str,
    content: str,
    title: str = "",
    status: str = "publish",
) -> dict:
    """Update an existing manual Markdown knowledge entry.

    ``knowledge_id`` is the ID returned by ``create_knowledge_from_text`` or
    ``list_knowledge``. ``content`` is required. Leave ``title`` empty to keep
    the current title. ``status`` defaults to ``"publish"`` so the new content
    is re-indexed; pass ``"draft"`` to save without indexing.
    """
    return client.update_knowledge_from_text(
        knowledge_id, content, title=title, status=status
    )


@mcp.tool()
def list_knowledge(
    kb_id: str,
    page: int = 1,
    page_size: int = 20,
    folder_path: str | None = None,
    folder_scope: str = "",
) -> dict:
    """List knowledge entries in a knowledge base.

    ``folder_path`` optionally filters to one folder (``""`` = root).
    Use ``folder_scope="subtree"`` (or "all") to include descendants.
    """
    return client.list_knowledge(
        kb_id, page, page_size, folder_path=folder_path, folder_scope=folder_scope
    )


@mcp.tool()
def get_knowledge(knowledge_id: str) -> dict:
    """Get knowledge details."""
    return client.get_knowledge(knowledge_id)


@mcp.tool()
def delete_knowledge(knowledge_id: str) -> dict:
    """Delete a knowledge entry."""
    return client.delete_knowledge(knowledge_id)


@mcp.tool()
def create_model(
    name: str,
    type: str,
    description: str,
    source: str = "local",
    base_url: str = "",
    api_key: str = "",
    is_default: bool = False,
) -> dict:
    """Create a new model configuration (type: KnowledgeQA, Embedding, or Rerank)."""
    parameters = {"base_url": base_url, "api_key": api_key}
    return client.create_model(name, type, source, description, parameters, is_default)


@mcp.tool()
def list_models() -> dict:
    """List all models."""
    return client.list_models()


@mcp.tool()
def get_model(model_id: str) -> dict:
    """Get model details."""
    return client.get_model(model_id)


@mcp.tool()
def create_session(
    kb_id: str | None = None,
    max_rounds: int = 5,
    enable_rewrite: bool = True,
    fallback_response: str = "Sorry, I cannot answer this question.",
    summary_model_id: str = "",
    title: str = "",
    description: str = "",
) -> dict:
    """Create a chat session. No knowledge base is required.

    To retrieve from a knowledge base, pass knowledge_base_ids to chat or agent_chat.
    Older servers can still receive kb_id (UUID or name) and the session strategy.
    """
    return client.create_session(
        kb_id=client.resolve_kb_id(kb_id) if kb_id is not None else None,
        max_rounds=max_rounds,
        enable_rewrite=enable_rewrite,
        fallback_response=fallback_response,
        summary_model_id=summary_model_id,
        title=title,
        description=description,
    )


@mcp.tool()
def get_session(session_id: str) -> dict:
    """Get session details."""
    return client.get_session(session_id)


@mcp.tool()
def list_sessions(page: int = 1, page_size: int = 20) -> dict:
    """List chat sessions."""
    return client.list_sessions(page, page_size)


@mcp.tool()
def delete_session(session_id: str) -> dict:
    """Delete a session."""
    return client.delete_session(session_id)


@mcp.tool()
async def chat(
    session_id: str,
    query: str,
    knowledge_base_ids: list[str] | None = None,
    web_search_enabled: bool = False,
) -> dict:
    """RAG pipeline chat: retrieve relevant chunks from knowledge bases, then summarise with LLM.

    ALWAYS provide knowledge_base_ids (names like 'my-knowledge-base' or UUIDs) so
    retrieval can run — without them the answer is based on LLM knowledge only.
    Use list_knowledge_bases or list_shared_knowledge_bases to discover available knowledge bases.
    For multi-step reasoning or tool-calling use agent_chat instead.
    """
    kb_ids = (
        [await asyncio.to_thread(client.resolve_kb_id, k) for k in knowledge_base_ids]
        if knowledge_base_ids
        else None
    )
    fn = functools.partial(
        client.chat,
        session_id,
        query,
        knowledge_base_ids=kb_ids,
        web_search_enabled=web_search_enabled,
    )
    # get_running_loop() is the correct API inside async functions.
    return await asyncio.get_running_loop().run_in_executor(None, fn)


@mcp.tool()
async def agent_chat(
    session_id: str,
    query: str,
    agent_id: str,
    knowledge_base_ids: list[str] | None = None,
    web_search_enabled: bool = False,
) -> dict:
    """The agent selects available tools such as search_knowledge, web_search and query_table.

    REQUIRED: agent_id (name or UUID) — use list_agents to discover agents.
    Optional knowledge_base_ids (names or UUIDs) override or supplement the
    agent's default knowledge bases. Omit them to use the agent's configured scope.
    """
    resolved_agent_id = await asyncio.to_thread(client.resolve_agent_id, agent_id)
    kb_ids = (
        [await asyncio.to_thread(client.resolve_kb_id, k) for k in knowledge_base_ids]
        if knowledge_base_ids
        else None
    )
    fn = functools.partial(
        client.agent_chat,
        session_id,
        query,
        resolved_agent_id,
        knowledge_base_ids=kb_ids,
        web_search_enabled=web_search_enabled,
    )
    return await asyncio.get_running_loop().run_in_executor(None, fn)


@mcp.tool()
def list_agents(page: int = 1, page_size: int = 50) -> dict:
    """List all custom agents available to the current tenant.

    Use this to discover agent IDs, names, and their KB selection mode before
    calling agent_chat.
    """
    return client.list_agents(page=page, page_size=page_size)


@mcp.tool()
def get_agent(agent_id: str) -> dict:
    """Get full configuration of a single agent by UUID or name.

    Check kb_selection_mode and knowledge_bases fields: if kb_selection_mode is
    'none' or 'selected' with an empty knowledge_bases list, you MUST pass
    knowledge_base_ids when calling agent_chat.
    """
    resolved_id = client.resolve_agent_id(agent_id)
    return client.get_agent(resolved_id)


@mcp.tool()
def list_chunks(knowledge_id: str, page: int = 1, page_size: int = 20) -> dict:
    """List chunks (text segments) of a knowledge entry."""
    return client.list_chunks(knowledge_id, page, page_size)


@mcp.tool()
def delete_chunk(knowledge_id: str, chunk_id: str) -> dict:
    """Delete a chunk."""
    return client.delete_chunk(knowledge_id, chunk_id)


@mcp.tool()
def wiki_search(kb_id: str, query: str, limit: int = 10) -> dict:
    """Search wiki pages by full-text query.

    Returns matching wiki pages with title, slug, summary, and content snippets.
    """
    return client.wiki_search(kb_id, query, limit)


@mcp.tool()
def wiki_read_page(kb_id: str, slug: str) -> dict:
    """Read a wiki page by its slug.

    Returns full markdown content, metadata, inbound/outbound links, and source
    references. slug example: 'entity/acme-corp', 'concept/rag'.
    """
    return client.wiki_read_page(kb_id, slug)


@mcp.tool()
def wiki_index_view(
    kb_id: str, limit: int = 50, page_type: str = "", cursor: str = ""
) -> dict:
    """Get a structured wiki index with per-type directory groups.

    Pass a group's type as page_type and its next_cursor as cursor to read
    the next window of that group.
    """
    return client.wiki_index_view(kb_id, limit, page_type, cursor)


@mcp.tool()
def wiki_graph(
    kb_id: str,
    mode: str = "overview",
    center: str = "",
    depth: int = 1,
    limit: int = 500,
    page_types: str = "",
) -> dict:
    """Get a slice of the wiki link graph (nodes + directed edges).

    mode=overview returns the top-N most-connected pages. mode=ego returns
    the BFS neighborhood of ``center`` (a page slug from wiki_search).
    ``page_types`` is an optional comma-separated type allow-list (e.g.
    ``entity,concept``). depth max 3, limit max 2000.

    Typical flow: wiki_search → wiki_graph(mode="ego", center=slug) →
    wiki_read_page.
    """
    if mode not in ("overview", "ego"):
        raise ValueError("mode must be 'overview' or 'ego'")
    if mode == "ego" and not center:
        raise ValueError("center slug is required when mode='ego'")
    # Match REST handler bounds so MCP callers get a clear error instead of
    # a silent server-side clamp surprise in the response meta.
    depth = max(1, min(int(depth), 3))
    limit = max(1, min(int(limit), 2000))
    return client.wiki_graph(
        kb_id,
        mode=mode,
        center=center,
        depth=depth,
        limit=limit,
        page_types=page_types,
    )


# ---------------------------------------------------------------------------
# Transports
# ---------------------------------------------------------------------------


async def run_stdio():
    """Run the MCP server using stdio transport."""
    set_active_transport("stdio")
    await mcp.run_stdio_async()


async def run_sse(host: str, port: int):
    """Run the MCP server using SSE transport (legacy MCP clients)."""
    set_active_transport("sse")
    auth_token = require_network_transport_auth("sse")
    try:
        import uvicorn
    except ImportError as e:
        raise ImportError(
            f"SSE transport requires 'starlette' and 'uvicorn': pip install starlette uvicorn\n{e}"
        ) from e

    starlette_app = MCPAuthMiddleware(
        mcp.sse_app(host=host, message_path=SSE_MESSAGE_PATH),
        auth_token,
    )

    logger.info("Starting SSE MCP server on %s:%d", host, port)
    logger.info("SSE endpoint:  http://%s:%d/sse", host, port)
    logger.info("SSE messages: http://%s:%d%s", host, port, SSE_MESSAGE_PATH)
    config = uvicorn.Config(starlette_app, host=host, port=port, log_level="info")
    server = uvicorn.Server(config)
    await server.serve()


async def run_http(host: str, port: int):
    """Run the MCP server using Streamable HTTP transport (MCP 2025-03-26 spec)."""
    set_active_transport("http")
    auth_token = require_network_transport_auth("http")
    try:
        import uvicorn
    except ImportError as e:
        raise ImportError(
            f"HTTP transport requires 'starlette' and 'uvicorn': pip install starlette uvicorn\n{e}"
        ) from e

    starlette_app = MCPAuthMiddleware(
        mcp.streamable_http_app(host=host, stateless_http=STREAMABLE_HTTP_STATELESS),
        auth_token,
    )

    logger.info("Starting Streamable HTTP MCP server on %s:%d", host, port)
    logger.info("MCP endpoint:  http://%s:%d/mcp", host, port)
    config = uvicorn.Config(starlette_app, host=host, port=port, log_level="info")
    server = uvicorn.Server(config)
    await server.serve()


# Backward-compatible alias used by run_server.py
run = run_stdio



def main():
    """Main entry point — supports stdio, sse, and http transports.

    Transport selection (in priority order):
      1. --transport CLI flag
      2. MCP_TRANSPORT environment variable
      3. Default: stdio
    """
    parser = argparse.ArgumentParser(description="WeKnora MCP Server")
    parser.add_argument(
        "--transport",
        choices=["stdio", "sse", "http"],
        default=os.getenv("MCP_TRANSPORT", "stdio"),
        help="Transport type: stdio (default), sse, or http",
    )
    parser.add_argument(
        "--host",
        default=os.getenv("MCP_HOST", "127.0.0.1"),
        help="Bind host for network transports (default: 127.0.0.1)",
    )
    parser.add_argument(
        "--port",
        type=int,
        default=os.getenv("MCP_PORT", "8000"),
        help="Bind port for network transports (default: 8000)",
    )
    args = parser.parse_args()

    if args.transport == "stdio":
        asyncio.run(run_stdio())
    elif args.transport == "sse":
        asyncio.run(run_sse(args.host, args.port))
    elif args.transport == "http":
        asyncio.run(run_http(args.host, args.port))


if __name__ == "__main__":
    main()
