#!/usr/bin/env python3
"""
WeKnora MCP Server

A Model Context Protocol server that provides access to the WeKnora knowledge management API.
"""

import argparse
import asyncio
import contextvars
import functools
import hashlib
import inspect
import json
import logging
import os
import re
import secrets
import sys
import threading
import time
import uuid
from typing import Any, Dict
from datetime import datetime, timezone
from usage_outbox import UsageOutbox
from urllib.parse import parse_qs

import urllib3
import requests
from mcp.server import MCPServer
from mcp.server.auth.middleware.bearer_auth import AuthenticatedUser
from mcp.server.auth.provider import AccessToken
from requests.exceptions import RequestException
from upload_paths import resolve_upload_file_path, set_active_transport

# Set up logging configuration for the MCP server
logging.basicConfig(level=logging.INFO)
logger = logging.getLogger(__name__)

# Configuration - Load from environment variables with defaults
WEKNORA_BASE_URL = os.getenv("WEKNORA_BASE_URL", "http://localhost:8080/api/v1")
WEKNORA_API_KEY = os.getenv("WEKNORA_API_KEY", "")
WEKNORA_TENANT_ID = os.getenv("WEKNORA_TENANT_ID", "").strip()
# Chat SSE read timeout in seconds. LLM responses can be slow; default 300s.
try:
    WEKNORA_CHAT_TIMEOUT = int(os.getenv("WEKNORA_CHAT_TIMEOUT", "300"))
except ValueError:
    logger.warning("WEKNORA_CHAT_TIMEOUT is not a valid integer; falling back to 300s.")
    WEKNORA_CHAT_TIMEOUT = 300

# Bound the data accumulated while waiting for an SSE event's blank line.
MAX_SSE_EVENT_BYTES = 8 * 1024 * 1024

# Network transport defaults kept for backward compatibility with pre-2.x deployments.
SSE_MESSAGE_PATH = "/sse/messages/"
STREAMABLE_HTTP_STATELESS = True

# The API key selected for the current network request.  Context variables are
# copied into the worker thread used by MCPServer for synchronous tools, which
# keeps concurrent users isolated without changing every tool signature.
_request_api_key: contextvars.ContextVar[str] = contextvars.ContextVar(
    "weknora_mcp_request_api_key", default=""
)
_request_tenant_id: contextvars.ContextVar[str] = contextvars.ContextVar(
    "weknora_mcp_request_tenant_id", default=""
)
_request_invocation_id: contextvars.ContextVar[str] = contextvars.ContextVar(
    "weknora_mcp_request_invocation_id", default=""
)
_usage_resources = contextvars.ContextVar("mcp_usage_resources", default=None)
_active_mcp_transport = "stdio"


def network_auth_mode() -> str:
    """Return the configured network authentication mode.

    ``shared`` preserves the legacy gateway secret and uses the process-wide
    WEKNORA_API_KEY. ``weknora_api_key`` treats each caller's bearer token as
    its own scoped WeKnora tenant API key and forwards it to the REST API.
    """
    return os.getenv("MCP_AUTH_MODE", "shared").strip().lower()


def network_transport_auth_token() -> str:
    """Shared secret clients must present for SSE/HTTP transports."""
    return os.getenv("MCP_SERVER_AUTH_TOKEN", "").strip()


def require_network_transport_auth(transport: str) -> str:
    """SSE/HTTP must not start without a configured auth token."""
    mode = network_auth_mode()
    if mode not in ("shared", "weknora_api_key"):
        logger.error(
            "Unsupported MCP_AUTH_MODE=%r; expected 'shared' or " "'weknora_api_key'.",
            mode,
        )
        sys.exit(1)
    if mode == "weknora_api_key":
        return ""

    if transport in ("sse", "http"):
        logger.error(
            "MCP_AUTH_MODE=weknora_api_key is required for network transports; "
            "shared credentials cannot enforce employee account suspension."
        )
        sys.exit(1)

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


class WorkspaceRequiredError(Exception):
    """The supplied key is valid only when a target workspace is selected."""


async def validate_weknora_api_key(api_key: str, tenant_id: str = "") -> bool:
    """Validate a passthrough key before exposing the MCP protocol surface."""

    def _validate() -> bool:
        verify_ssl = os.getenv("WEKNORA_VERIFY_SSL", "true").lower() != "false"
        try:
            response = requests.get(
                f"{WEKNORA_BASE_URL}/auth/me",
                headers={"X-API-Key": api_key, **({"X-Tenant-ID": tenant_id} if tenant_id else {})},
                timeout=10,
                verify=verify_ssl,
            )
            if response.status_code == 409:
                raise WorkspaceRequiredError()
            if not response.ok:
                return False
            data = response.json().get("data", {})
            return (
                data.get("credential_scope_type") == "user_mcp"
                and data.get("user", {}).get("is_active") is True
            )
        except (ValueError, TypeError, AttributeError):
            return False
        except RequestException as exc:
            logger.warning("Unable to validate MCP caller API key: %s", exc)
            return False

    return await asyncio.to_thread(_validate)


class MCPAuthMiddleware:
    """Authenticate network MCP requests and select their WeKnora identity."""

    def __init__(
        self,
        app,
        token: str,
        auth_mode: str | None = None,
        api_key_validator=None,
    ):
        self.app = app
        self.token = token
        self.auth_mode = auth_mode or network_auth_mode()
        self.api_key_validator = api_key_validator or validate_weknora_api_key
        # Only live, server-issued SSE endpoints are registered. The key is a
        # one-way credential/workspace digest plus the server's session ID.
        self._sse_auth_channels = {}

    async def _reject_sse_rpc(self, scope, receive, principal_id):
        """Complete a denied RPC on its authenticated stream; never dispatch it.

        Some legacy SDKs swallow a message POST's HTTPStatusError, leaving the
        RPC pending on the separate GET stream. Keep POST 401 and send only an
        authentication error on the exact original principal/session channel.
        """
        if scope.get("method") != "POST":
            return
        query = parse_qs(scope.get("query_string", b"").decode("ascii", errors="ignore"))
        session_id = query.get("session_id", [""])[0]
        channel = self._sse_auth_channels.get((principal_id, session_id))
        if channel is None:
            return

        async def read_rpc():
            body = bytearray()
            while True:
                message = await receive()
                if message.get("type") != "http.request":
                    return None
                body.extend(message.get("body", b""))
                if len(body) > 65536:
                    return None
                if not message.get("more_body", False):
                    return json.loads(body)

        try:
            rpc = await asyncio.wait_for(read_rpc(), 1)
            if not isinstance(rpc, dict) or rpc.get("jsonrpc") != "2.0":
                return
            rpc_id = rpc.get("id")
            if isinstance(rpc_id, bool) or not isinstance(rpc_id, (str, int)):
                return
            if isinstance(rpc_id, str) and len(rpc_id) > 256:
                return
            error = {"jsonrpc": "2.0", "id": rpc_id, "error": {
                "code": -32001, "message": "Authentication failed; reconnect with a valid credential"}}
            frame = ("event: message\r\ndata: " + json.dumps(error) + "\r\n\r\n").encode()
            await asyncio.wait_for(channel({"type": "http.response.body", "body": frame, "more_body": True}), 2)
        except (ValueError, TypeError, OSError, RuntimeError, asyncio.TimeoutError):
            # Disconnected or malformed requests remain denied with HTTP 401.
            return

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
        tenant_id = headers.get("x-tenant-id", "").strip()
        principal_id = hashlib.sha256(f"{provided}:{tenant_id}".encode("utf-8")).hexdigest()

        body_parts: list[bytes] = []
        invocation_token = None
        original_receive = receive

        async def receive_with_invocation_id():
            nonlocal invocation_token
            message = await original_receive()
            if message.get("type") == "http.request":
                body_parts.append(message.get("body", b""))
                if not message.get("more_body", False):
                    try:
                        rpc = json.loads(b"".join(body_parts))
                        if rpc.get("method") == "tools/call":
                            rpc_id = str(rpc.get("id", ""))
                            session_id = headers.get("mcp-session-id", "")
                            request_identity = (
                                headers.get("x-request-id")
                                or (f"{session_id}:{rpc_id}" if session_id and rpc_id else "")
                                or rpc_id
                            )
                            if request_identity:
                                tool_name = rpc.get("params", {}).get("name", "")
                                digest = hashlib.sha256(
                                    f"{provided}:{tenant_id}:{request_identity}:{tool_name}".encode("utf-8")
                                ).hexdigest()
                                invocation_token = _request_invocation_id.set("mcp:" + digest)
                    except (ValueError, TypeError, AttributeError):
                        pass
            return message

        authorized = bool(provided)
        if self.auth_mode == "shared":
            authorized = authorized and secrets.compare_digest(provided, self.token)
        elif authorized:
            try:
                # The optional one-argument fallback keeps injected validators
                # and older tenant-key integrations compatible.
                try:
                    authorized = await self.api_key_validator(provided, tenant_id)
                except TypeError:
                    authorized = await self.api_key_validator(provided)
            except WorkspaceRequiredError:
                body = b'{"error":"workspace required","code":"TENANT_REQUIRED"}'
                await send({"type":"http.response.start","status":409,"headers":[[b"content-type",b"application/json"]]})
                await send({"type":"http.response.body","body":body})
                return

        if not authorized:
            if provided and self.auth_mode == "weknora_api_key":
                await self._reject_sse_rpc(scope, receive, principal_id)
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

        request_key_token = None
        registered_channels = []
        send_lock = asyncio.Lock()
        endpoint_bytes = bytearray()
        stream_closed = asyncio.Event()

        async def reject_and_close(message):
            async with send_lock:
                if stream_closed.is_set():
                    return
                await send(message)
                await send({"type": "http.response.body", "body": b"", "more_body": False})
                stream_closed.set()

        async def receive_until_closed():
            if scope.get("method") != "GET":
                return await receive_with_invocation_id()
            incoming = asyncio.create_task(receive_with_invocation_id())
            closing = asyncio.create_task(stream_closed.wait())
            try:
                done, _ = await asyncio.wait((incoming, closing), return_when=asyncio.FIRST_COMPLETED)
                if closing in done:
                    return {"type": "http.disconnect"}
                return incoming.result()
            finally:
                for task in (incoming, closing):
                    if not task.done():
                        task.cancel()
                await asyncio.gather(incoming, closing, return_exceptions=True)

        async def send_with_auth_channel(message):
            async with send_lock:
                if stream_closed.is_set():
                    return
                await send(message)
                if (scope.get("method") == "GET" and scope.get("path", "").rstrip("/").endswith("/sse")
                        and message.get("type") == "http.response.body" and not registered_channels):
                    endpoint_bytes.extend(message.get("body", b""))
                    if len(endpoint_bytes) > 8192:
                        endpoint_bytes.clear()
                        return
                    match = re.search(rb"event: endpoint\r?\ndata: ([^\r\n]+)", endpoint_bytes)
                    if match:
                        query = match.group(1).decode("ascii").partition("?")[2]
                        session_id = parse_qs(query).get("session_id", [""])[0]
                        if re.fullmatch(r"[a-fA-F0-9]{32}", session_id):
                            key = (principal_id, session_id)
                            self._sse_auth_channels[key] = reject_and_close
                            registered_channels.append(key)
        if self.auth_mode == "weknora_api_key":
            # MCP's legacy SSE transport binds message POSTs to the principal
            # that opened the stream by comparing scope["user"].  Use only a
            # one-way digest as the identity so the plaintext key never enters
            # transport logs or session metadata.
            principal_id = hashlib.sha256(f"{provided}:{tenant_id}".encode("utf-8")).hexdigest()
            scope["user"] = AuthenticatedUser(
                AccessToken(
                    token="",
                    client_id=f"weknora-api-key:{principal_id}",
                    scopes=["mcp"],
                )
            )
            request_key_token = _request_api_key.set(provided)
            request_tenant_token = _request_tenant_id.set(tenant_id)
        try:
            await self.app(scope, receive_until_closed, send_with_auth_channel)
        finally:
            for key in registered_channels:
                if self._sse_auth_channels.get(key) is reject_and_close:
                    self._sse_auth_channels.pop(key, None)
            if invocation_token is not None:
                _request_invocation_id.reset(invocation_token)
            if request_key_token is not None:
                _request_api_key.reset(request_key_token)
                _request_tenant_id.reset(request_tenant_token)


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
    for item in data or []:
        if not isinstance(item, dict):
            continue
        nested = item.get("knowledge_base")
        if isinstance(nested, dict) and nested.get("id"):
            out.append(nested)
        elif item.get("id"):
            out.append(item)
    return out


class WeKnoraClient:
    """Client for interacting with WeKnora API"""

    def __init__(self, base_url: str, api_key: str):
        """Initialize the WeKnora API client with base URL and authentication"""
        self.base_url = base_url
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
        session.headers.update({"Content-Type": "application/json"})
        return session

    def _auth_headers(self) -> Dict[str, str]:
        """Build auth headers for the current MCP caller.

        Network passthrough mode resolves the key from request-local context;
        stdio and legacy shared-secret mode continue using WEKNORA_API_KEY.
        """
        api_key = _request_api_key.get() or self.api_key
        tenant_id = _request_tenant_id.get() or WEKNORA_TENANT_ID
        return {"X-API-Key": api_key, **({"X-Tenant-ID": tenant_id} if tenant_id else {})}

    @property
    def session(self) -> requests.Session:
        if not getattr(self._session_local, "session", None):
            self._session_local.session = self._new_session()
        return self._session_local.session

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
        try:
            headers = dict(kwargs.pop("headers", {}) or {})
            headers.update(self._auth_headers())
            # Execute HTTP request with the specified method
            response = self.session.request(method, url, headers=headers, **kwargs)
            # Raise exception for HTTP error status codes (4xx, 5xx)
            response.raise_for_status()
            # Parse and return JSON response
            data = response.json()
            state = _usage_resources.get()
            if state is not None:
                match = re.match(r"^/(?:knowledge-bases|knowledgebase)/([^/]+)/(?:hybrid-search|wiki/)", endpoint)
                if match:
                    state["targets"].add(match[1])
                for kb_id in _response_kb_ids(data):
                    state["hits"].add(kb_id)
            return data
        except RequestException as e:
            logger.error(f"API request failed: {e}")
            raise

    def _usage_delivery(self):
        with _usage_outbox_lock:
            outbox = getattr(self, "_usage_outbox", None)
            if outbox is None:
                outbox = self._usage_outbox = UsageOutbox(f"{self.base_url}/usage/mcp-events")
        return outbox

    def _usage_headers(self, shared_gateway):
        return {"Content-Type": "application/json", "X-WeKnora-MCP-Shared-Gateway": "true" if shared_gateway else "false", **self._auth_headers()}

    def begin_mcp_usage(self, payload):
        if not (_request_api_key.get() or self.api_key):
            return
        try:
            shared = _active_mcp_transport != "stdio" and network_auth_mode() == "shared"
            self._usage_delivery().enqueue(payload, self._usage_headers(shared), active=True)
        except Exception:
            logger.error("MCP usage admission spool unavailable; collection degraded")

    def report_mcp_usage(self, payload: Dict[str, Any], shared_gateway: bool = False) -> None:
        """Persist one final invocation locally; delivery never delays retrieval."""
        self._usage_delivery().enqueue(payload, self._usage_headers(shared_gateway))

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
        return self._request("GET", f"/tenants/{tenant_id}")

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
        return self._request("GET", f"/knowledge-bases/{kb_id}")

    def update_knowledge_base(self, kb_id: str, updates: Dict) -> Dict:
        """Update knowledge base"""
        return self._request("PUT", f"/knowledge-bases/{kb_id}", json=updates)

    def delete_knowledge_base(self, kb_id: str) -> Dict:
        """Delete knowledge base"""
        return self._request("DELETE", f"/knowledge-bases/{kb_id}")

    # ── UUID pattern (8-4-4-4-12 hex) ──────────────────────────────────────
    _UUID_RE = re.compile(
        r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
        re.IGNORECASE,
    )

    def resolve_agent_id(self, agent_id_or_name: str) -> str:
        """Resolve an agent ID or name to its canonical ID.

        If *agent_id_or_name* is already a UUID it is returned unchanged.
        Otherwise all agents are listed and the first one whose ``id``
        matches exactly or whose ``name`` matches case-insensitively is
        returned.
        Raises ValueError when no match is found.
        """
        if self._UUID_RE.match(agent_id_or_name):
            return agent_id_or_name
        resp = self._request("GET", "/agents")
        agents = resp.get("data", resp) if isinstance(resp, dict) else resp
        if isinstance(agents, dict):
            agents = agents.get("list", agents.get("items", []))
        needle = agent_id_or_name.lower()
        for agent in agents or []:
            if not isinstance(agent, dict):
                continue
            if agent.get("id") == agent_id_or_name:
                return agent["id"]
            if agent.get("name", "").lower() == needle:
                return agent["id"]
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
            "POST", f"/knowledge-bases/{kb_id}/hybrid-search", json=data
        )

    # Knowledge Management - Methods for creating and managing knowledge entries
    def create_knowledge_from_file(
        self,
        kb_id: str,
        file_path: str,
        enable_multimodel: bool = True,
        file_name: str = "",
    ) -> Dict:
        """Create knowledge from a local file with optional multimodal processing.

        ``file_name`` may be a path-qualified name (``docs/spec/design.pdf``);
        the backend splits it into ``folder_path`` + display name.
        """
        safe_path = resolve_upload_file_path(file_path)
        with open(safe_path, "rb") as f:
            files = {"file": f}
            data = {"enable_multimodel": str(enable_multimodel).lower()}
            if file_name:
                data["fileName"] = file_name
            # Temporarily remove Content-Type header for multipart/form-data request
            # (requests will set it automatically with boundary)
            headers = self.session.headers.copy()
            del headers["Content-Type"]
            headers.update(self._auth_headers())
            # Use requests.post directly instead of session to avoid header conflicts
            response = requests.post(
                f"{self.base_url}/knowledge-bases/{kb_id}/knowledge/file",
                headers=headers,
                files=files,
                data=data,
                verify=self.verify_ssl,
            )
            response.raise_for_status()
            return response.json()

    def create_knowledge_from_url(
        self, kb_id: str, url: str, enable_multimodel: bool = True
    ) -> Dict:
        """Create knowledge from a web URL with optional multimodal processing"""
        data = {
            "url": url,  # Web URL to fetch and process
            "enable_multimodel": enable_multimodel,  # Enable image/multimodal extraction
        }
        return self._request(
            "POST", f"/knowledge-bases/{kb_id}/knowledge/url", json=data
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
            "POST", f"/knowledge-bases/{kb_id}/knowledge/manual", json=data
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
        return self._request("PUT", f"/knowledge/manual/{knowledge_id}", json=data)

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
        ``folder_scope`` is passed through when the backend supports
        scoped folder listing.
        """
        params = {"page": page, "page_size": page_size}
        if folder_path is not None:
            params["folder_path"] = folder_path
        if folder_scope:
            params["folder_scope"] = folder_scope
        return self._request(
            "GET", f"/knowledge-bases/{kb_id}/knowledge", params=params
        )

    def get_knowledge(self, knowledge_id: str) -> Dict:
        """Get knowledge details"""
        return self._request("GET", f"/knowledge/{knowledge_id}")

    def delete_knowledge(self, knowledge_id: str) -> Dict:
        """Delete knowledge"""
        return self._request("DELETE", f"/knowledge/{knowledge_id}")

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
        return self._request("GET", f"/models/{model_id}")

    # Session Management - Methods for managing chat sessions
    def create_session(
        self,
        kb_id: str,
        max_rounds: int = 5,
        enable_rewrite: bool = True,
        fallback_response: str = "Sorry, I cannot answer this question.",
        summary_model_id: str = "",
        title: str = "",
        description: str = "",
    ) -> Dict:
        """Create a new chat session with strategy configuration"""
        strategy = {
            "max_rounds": max_rounds,
            "enable_rewrite": enable_rewrite,
            "fallback_strategy": "FIXED_RESPONSE",
            "fallback_response": fallback_response,
            "embedding_top_k": 10,
            "keyword_threshold": 0.5,
            "vector_threshold": 0.7,
            "summary_model_id": summary_model_id,
        }
        data = {
            "knowledge_base_id": kb_id,
            "session_strategy": strategy,
        }
        if title:
            data["title"] = title
        if description:
            data["description"] = description
        return self._request("POST", "/sessions", json=data)

    def get_session(self, session_id: str) -> Dict:
        """Get session details"""
        return self._request("GET", f"/sessions/{session_id}")

    def list_sessions(self, page: int = 1, page_size: int = 20) -> Dict:
        """List sessions"""
        params = {"page": page, "page_size": page_size}
        return self._request("GET", "/sessions", params=params)

    def delete_session(self, session_id: str) -> Dict:
        """Delete session"""
        return self._request("DELETE", f"/sessions/{session_id}")

    # Chat Functionality - Methods for conversational interactions
    def _consume_sse_stream(self, url: str, body: Dict[str, Any]) -> Dict:
        """POST to *url* with *body*, consume the SSE stream, and return the assembled result.

        Centralised helper used by both chat() and agent_chat().
        Timeout: (10s connect, WEKNORA_CHAT_TIMEOUT read) — configurable via env var.

        Server-Sent Events (SSE) stream format:
          data: {"response_type": "answer", "content": "..."}
          data: {"response_type": "references", "knowledge_references": [...]}
          data: {"response_type": "complete"}

        A blank line ends each event; multiple data lines are joined with newlines.
        We accumulate answer chunks and extract references, returning them as a dict.
        """
        try:
            # POST with stream=True to receive server-sent events incrementally
            # Timeout: 10s to establish connection, WEKNORA_CHAT_TIMEOUT for reading response
            response = self.session.post(
                url,
                json=body,
                stream=True,
                headers=self._auth_headers(),
                timeout=(10, WEKNORA_CHAT_TIMEOUT),
            )
            response.raise_for_status()

            answer_chunks: list = []
            references: list = []
            debug_events: list = []
            data_lines: list[str] = []
            event_bytes = 0

            # Use context manager to ensure the connection is returned to the pool
            # even when breaking early on a 'complete' event.
            with response:
                for raw_line in response.iter_lines():
                    if isinstance(raw_line, bytes):
                        raw_line = raw_line.decode("utf-8")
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
                    debug_events.append(
                        {
                            "type": response_type,
                            "content": event_data.get("content", "")[:80],
                        }
                    )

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
                    elif response_type == "complete":
                        break

            return {
                "answer": "".join(answer_chunks),
                "references": references,
                "_debug_events": debug_events,
            }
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
        url = f"{self.base_url}/knowledge-chat/{session_id}"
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
        tool selection (knowledge_search, web_search, SQL, etc.).
        The agent autonomously decides which knowledge bases to query;
        pass *knowledge_base_ids* to override or supplement the agent's default KBs.
        """
        url = f"{self.base_url}/agent-chat/{session_id}"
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
        return self._request(
            "GET", "/agents", params={"page": page, "page_size": page_size}
        )

    def get_agent(self, agent_id: str) -> Dict:
        """Get full config of a single agent by UUID."""
        return self._request("GET", f"/agents/{agent_id}")

    # Chunk Management - Methods for managing knowledge chunks (text segments)
    def list_chunks(
        self, knowledge_id: str, page: int = 1, page_size: int = 20
    ) -> Dict:
        """List text chunks of a knowledge entry with pagination"""
        params = {"page": page, "page_size": page_size}
        return self._request("GET", f"/chunks/{knowledge_id}", params=params)

    def delete_chunk(self, knowledge_id: str, chunk_id: str) -> Dict:
        """Delete a chunk"""
        return self._request("DELETE", f"/chunks/{knowledge_id}/{chunk_id}")

    # Wiki Read-Only - Methods for querying LLM-generated wiki pages
    def wiki_search(self, kb_id: str, query: str, limit: int = 10) -> Dict:
        """Search wiki pages by full-text query"""
        return self._request(
            "GET",
            f"/knowledgebase/{kb_id}/wiki/search",
            params={"q": query, "limit": limit},
        )

    def wiki_read_page(self, kb_id: str, slug: str) -> Dict:
        """Read a wiki page by slug, returns full markdown + metadata + links"""
        return self._request("GET", f"/knowledgebase/{kb_id}/wiki/pages/{slug}")

    def wiki_index_view(self, kb_id: str, limit: int = 50) -> Dict:
        """Get structured wiki index with per-type directory groups"""
        return self._request(
            "GET",
            f"/knowledgebase/{kb_id}/wiki/index",
            params={"limit": limit},
        )


# Initialize MCP server instance (mcp 2.x high-level API).
# MCPServer (formerly FastMCP) builds input schemas from function type hints
# and serializes plain return values automatically.
_usage_outbox_lock = threading.Lock()
mcp = MCPServer("weknora-server", version="1.1.1")
# Initialize WeKnora API client with configuration
client = WeKnoraClient(WEKNORA_BASE_URL, WEKNORA_API_KEY)
if WEKNORA_API_KEY:
    try:
        outbox = client._usage_delivery()
        outbox.register(client._usage_headers(False))
        outbox.register(client._usage_headers(True))
    except Exception:
        logger.error("MCP usage replay unavailable; collection degraded")



def _safe_resource_ids(arguments: Dict[str, Any]) -> tuple[list[str], list[str]]:
    """Extract bounded resource IDs without copying arbitrary tool arguments."""

    def values(*names: str) -> list[str]:
        result: list[str] = []
        for name in names:
            value = arguments.get(name)
            candidates = value if isinstance(value, list) else [value]
            for candidate in candidates:
                if isinstance(candidate, str) and 0 < len(candidate.strip()) <= 64:
                    result.append(candidate.strip())
        return list(dict.fromkeys(result))

    return (
        values("knowledge_base_id", "knowledge_base_ids", "kb_id", "kb_ids"),
        values("knowledge_id", "knowledge_ids"),
    )


def _response_kb_ids(value, depth=0):
    if depth > 12:
        return set()
    ids = set()
    if isinstance(value, dict):
        candidate = value.get("knowledge_base_id")
        if isinstance(candidate, str) and 0 < len(candidate) <= 64 and any(key in value for key in ("knowledge_id", "chunk_id", "slug")):
            ids.add(candidate)
        # Only backend result containers; never document content or metadata.
        for key in ("data", "results", "chunks", "pages", "documents", "references"):
            if key in value:
                ids.update(_response_kb_ids(value[key], depth + 1))
    elif isinstance(value, list):
        for item in value[:1000]:
            ids.update(_response_kb_ids(item, depth + 1))
    return set(sorted(ids)[:512])


def _usage_error(exc):
    if exc is None:
        return "tool_error"
    if isinstance(exc, (TimeoutError, requests.exceptions.Timeout)):
        return "timeout"
    if isinstance(exc, asyncio.CancelledError):
        return "canceled"
    status = getattr(getattr(exc, "response", None), "status_code", None)
    if status in (401, 403):
        return "permission_denied"
    if status == 429:
        return "rate_limited"
    # Preserve existing safe exception class compatibility, never its message.
    return type(exc).__name__[:64]


def _negotiated_usage_client(params):
    """Read SDK negotiation fields, including MCP 2's snake_case names."""
    unknown = {"client_name": "unknown", "client_version": "", "client_source": "unknown"}
    info = getattr(params, "client_info", getattr(params, "clientInfo", None))
    name = getattr(info, "name", None)
    version = getattr(info, "version", "") or ""
    def safe(value, limit):
        return isinstance(value, str) and len(value.encode("utf-8")) <= limit and not any(ord(c) < 32 for c in value)
    if not name or not safe(name, 128):
        return unknown
    return {"client_name": name, "client_version": version if safe(version, 64) else "",
            "client_source": "adapter_negotiated"}


def tracked_tool(function):
    """Attach safe execution metadata; the protocol callback finalizes once."""
    signature = inspect.signature(function)

    def report(started: float, succeeded: bool, exc: BaseException | None, args, kwargs, result=None):
        try:
            bound = signature.bind_partial(*args, **kwargs)
            kb_ids, knowledge_ids = _safe_resource_ids(dict(bound.arguments))
            state = _usage_resources.get() or {"targets": set(), "hits": set()}
            search = function.__name__ in ("hybrid_search", "search_knowledge", "grep_chunks", "wiki_search")
            targets = sorted(state["targets"]) if search else []
            hits = sorted(state["hits"] | _response_kb_ids(result)) if search and succeeded else []
            client_info = {"client_name": "unknown", "client_version": "", "client_source": "unknown"}
            try:
                params = mcp.get_context().session.client_params
                client_info = _negotiated_usage_client(params)
            except Exception:
                pass
            event_key = state.get("event_key") or _request_invocation_id.get() or f"mcp:{uuid.uuid4()}"
            payload = {
                    "event_key": event_key,
                    "tool_name": function.__name__,
                    "transport": _active_mcp_transport,
                    "success": succeeded,
                    "error_code": "" if succeeded else _usage_error(exc),
                    "occurred_at": state.get("occurred_at") or datetime.now(timezone.utc).isoformat(),
                    **client_info,
                    "latency_ms": max(0, int((time.monotonic() - started) * 1000)),
                    "request_id": event_key,
                    "knowledge_base_ids": kb_ids if succeeded and not search else [],
                    "target_knowledge_base_ids": targets,
                    "hit_knowledge_base_ids": hits,
                    "knowledge_ids": knowledge_ids if succeeded and function.__name__ in ("read_document", "get_knowledge", "get_document", "list_chunks") else [],
                }
            if state.get("protocol"):
                state["report_payload"] = payload
            else:
                client.report_mcp_usage(payload, shared_gateway=_active_mcp_transport != "stdio" and network_auth_mode() == "shared")
        except Exception as report_error:
            logger.warning(
                "MCP usage report failed tool=%s error_type=%s",
                function.__name__,
                type(report_error).__name__,
            )

    if inspect.iscoroutinefunction(function):
        @functools.wraps(function)
        async def async_wrapper(*args, **kwargs):
            started = time.monotonic()
            existing = _usage_resources.get()
            state = existing if existing and existing.get("protocol") else {"targets": set(), "hits": set(), "event_key": _request_invocation_id.get() or f"mcp:{uuid.uuid4()}", "occurred_at": datetime.now(timezone.utc).isoformat()}
            resource_token = _usage_resources.set(state)
            if not state.get("protocol"):
                client.begin_mcp_usage({"event_key": state["event_key"], "occurred_at": state["occurred_at"], "tool_name": function.__name__, "transport": _active_mcp_transport, "success": False, "error_code": "interrupted", "latency_ms": 0})
            try:
                result = await function(*args, **kwargs)
            except BaseException as exc:
                report(started, False, exc, args, kwargs)
                _usage_resources.reset(resource_token)
                raise
            succeeded = not (getattr(result, "is_error", getattr(result, "isError", False)) or isinstance(result, dict) and (result.get("isError") is True or result.get("success") is False))
            report(started, succeeded, None, args, kwargs, result)
            _usage_resources.reset(resource_token)
            return result

        return async_wrapper

    @functools.wraps(function)
    def sync_wrapper(*args, **kwargs):
        started = time.monotonic()
        existing = _usage_resources.get()
        state = existing if existing and existing.get("protocol") else {"targets": set(), "hits": set(), "event_key": _request_invocation_id.get() or f"mcp:{uuid.uuid4()}", "occurred_at": datetime.now(timezone.utc).isoformat()}
        resource_token = _usage_resources.set(state)
        if not state.get("protocol"):
            client.begin_mcp_usage({"event_key": state["event_key"], "occurred_at": state["occurred_at"], "tool_name": function.__name__, "transport": _active_mcp_transport, "success": False, "error_code": "interrupted", "latency_ms": 0})
        try:
            result = function(*args, **kwargs)
        except BaseException as exc:
            report(started, False, exc, args, kwargs)
            _usage_resources.reset(resource_token)
            raise
        succeeded = not (getattr(result, "is_error", getattr(result, "isError", False)) or isinstance(result, dict) and (result.get("isError") is True or result.get("success") is False))
        report(started, succeeded, None, args, kwargs, result)
        _usage_resources.reset(resource_token)
        return result

    return sync_wrapper


# Wrap registration once so all tools share the same instrumentation path.
_mcp_tool_decorator = mcp.tool


def _tracked_tool_registration(*args, **kwargs):
    register = _mcp_tool_decorator(*args, **kwargs)
    return lambda function: register(tracked_tool(function))


mcp.tool = _tracked_tool_registration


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
            "separators": ["."],
            "enable_multimodal": True,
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
    enable_multimodel: bool = True,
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
    enable_multimodel: bool = True,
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
    ``folder_scope`` is forwarded when the backend supports scoped listing.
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
    kb_id: str,
    max_rounds: int = 5,
    enable_rewrite: bool = True,
    fallback_response: str = "Sorry, I cannot answer this question.",
    summary_model_id: str = "",
    title: str = "",
    description: str = "",
) -> dict:
    """Create a new chat session bound to a knowledge base with a retrieval strategy.

    kb_id may be a UUID or a knowledge-base name (resolved automatically).
    """
    return client.create_session(
        kb_id=client.resolve_kb_id(kb_id),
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
        [client.resolve_kb_id(k) for k in knowledge_base_ids]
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
    """Agentic pipeline chat: the agent autonomously calls tools (knowledge_search, web_search, SQL, etc.).

    REQUIRED: agent_id (name or UUID) — use list_agents to discover agents.
    IMPORTANT: many agents have KBSelectionMode=none and NO built-in knowledge bases.
    In that case you MUST pass knowledge_base_ids, otherwise the agent will fail
    with 'no search targets available'. Use get_agent to inspect an agent's
    kb_selection_mode and knowledge_bases before calling. If kb_selection_mode is
    'none' or 'selected' with an empty list, always provide knowledge_base_ids.
    """
    resolved_agent_id = client.resolve_agent_id(agent_id)
    kb_ids = (
        [client.resolve_kb_id(k) for k in knowledge_base_ids]
        if knowledge_base_ids
        else None
    )
    # Pre-check: if no KB IDs provided, inspect agent config to detect
    # kb_selection_mode=none/selected-empty so we fail fast with a clear message
    # instead of the cryptic backend error "no search targets available".
    if not kb_ids:
        try:
            agent_info = client.get_agent(resolved_agent_id)
            cfg = (agent_info.get("data") or agent_info).get("config") or {}
            mode = cfg.get("kb_selection_mode", "selected")
            built_in_kbs = cfg.get("knowledge_bases") or []
            needs_kbs = (mode == "none") or (
                mode in ("selected", "") and not built_in_kbs
            )
            if needs_kbs:
                all_kbs = _normalize_kb_entries(
                    client.list_knowledge_bases()
                ) + _normalize_kb_entries(client.list_shared_knowledge_bases())
                seen_ids: set[str] = set()
                unique_kbs: list[Dict] = []
                for kb in all_kbs:
                    kb_id = kb.get("id")
                    if kb_id and kb_id not in seen_ids:
                        seen_ids.add(kb_id)
                        unique_kbs.append(kb)
                kb_summary = ", ".join(
                    f"{kb.get('name')} ({kb.get('id')})" for kb in unique_kbs[:10]
                )
                raise ValueError(
                    f"Agent '{agent_id}' has kb_selection_mode='{mode}' with no built-in "
                    f"knowledge bases. You must provide knowledge_base_ids. "
                    f"Available knowledge bases: [{kb_summary}]"
                )
        except ValueError:
            raise
        except Exception as preflight_err:
            logger.warning(
                "agent_chat preflight KB check failed (non-fatal): %s", preflight_err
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
def wiki_index_view(kb_id: str, limit: int = 50) -> dict:
    """Get a structured wiki index with per-type directory groups.

    Returns an overview of all wiki pages organized by type (entity, concept,
    summary, etc.).
    """
    return client.wiki_index_view(kb_id, limit)


# ---------------------------------------------------------------------------
# Transports
# ---------------------------------------------------------------------------


def _install_protocol_usage():
    """Account for validation/unknown-tool failures before function dispatch."""
    lowlevel = mcp._lowlevel_server
    original = lowlevel.get_request_handler("tools/call")

    async def observed(context, params):
        started = time.monotonic()
        known = mcp._tool_manager.get_tool(params.name) is not None
        name = params.name if known else "unknown"
        state = {"targets": set(), "hits": set(), "protocol": True,
                 "event_key": _request_invocation_id.get() or f"mcp:{uuid.uuid4()}",
                 "occurred_at": datetime.now(timezone.utc).isoformat()}
        token = _usage_resources.set(state)
        initial = {"event_key": state["event_key"], "occurred_at": state["occurred_at"],
                   "tool_name": name, "transport": _active_mcp_transport,
                   "client_name": "unknown", "client_source": "unknown",
                   "success": False, "error_code": "interrupted", "latency_ms": 0}
        client.begin_mcp_usage(initial)
        result, failure = None, None
        try:
            result = await original.handler(context, params)
            return result
        except BaseException as exc:
            failure = exc
            raise
        finally:
            try:
                payload = state.get("report_payload", dict(initial))
                if payload.get("client_source") == "unknown":
                    try:
                        payload.update(_negotiated_usage_client(context.session.client_params))
                    except Exception:
                        pass
                sdk_error = bool(getattr(result, "is_error", getattr(result, "isError", False)))
                succeeded = failure is None and result is not None and not sdk_error and payload.get("success", False)
                # A dispatched function populates report_payload; absent payload
                # means SDK validation/dispatch failed before the function ran.
                if "report_payload" not in state:
                    succeeded = False
                    payload["error_code"] = "unknown_tool" if not known else "invalid_arguments"
                elif not succeeded and not payload.get("error_code"):
                    payload["error_code"] = _usage_error(failure)
                if failure is not None:
                    payload["error_code"] = _usage_error(failure)
                payload["success"] = succeeded
                payload["latency_ms"] = max(0, int((time.monotonic() - started) * 1000))
                client.report_mcp_usage(payload, shared_gateway=_active_mcp_transport != "stdio" and network_auth_mode() == "shared")
            except Exception:
                logger.error("MCP protocol usage finalization failed; collection degraded")
            finally:
                _usage_resources.reset(token)

    lowlevel.add_request_handler("tools/call", original.params_type, observed)


_install_protocol_usage()


async def run_stdio():
    """Run the MCP server using stdio transport."""
    global _active_mcp_transport
    _active_mcp_transport = "stdio"
    set_active_transport("stdio")
    await mcp.run_stdio_async()


async def run_sse(host: str, port: int):
    """Run the MCP server using SSE transport (legacy MCP clients)."""
    global _active_mcp_transport
    _active_mcp_transport = "sse"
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
        network_auth_mode(),
    )

    logger.info("Starting SSE MCP server on %s:%d", host, port)
    logger.info("SSE endpoint:  http://%s:%d/sse", host, port)
    logger.info("SSE messages: http://%s:%d%s", host, port, SSE_MESSAGE_PATH)
    config = uvicorn.Config(starlette_app, host=host, port=port, log_level="info")
    server = uvicorn.Server(config)
    await server.serve()


async def run_http(host: str, port: int):
    """Run the MCP server using Streamable HTTP transport (MCP 2025-03-26 spec)."""
    global _active_mcp_transport
    _active_mcp_transport = "http"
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
        network_auth_mode(),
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
        default=int(os.getenv("MCP_PORT", "8000")),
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
