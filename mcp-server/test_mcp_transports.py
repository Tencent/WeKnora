#!/usr/bin/env python3
"""Regression tests for MCP 2.x transport compatibility."""

import asyncio
import os
import socket
import subprocess
import sys
import threading
import unittest
from pathlib import Path

MCP_SERVER_DIR = Path(__file__).resolve().parent

# Where curl discards the response body. `NUL` is Windows's null device;
# `/dev/null` is not a path curl can open there -- it prints the headers, then
# exits 23 ("write error"), which the readiness probe below reads as "not up".
NULL_SINK = "NUL" if os.name == "nt" else "/dev/null"


def _free_port() -> int:
    """Pick a port nothing is listening on.

    The test used to hardcode 19876, so it failed for any contributor who
    happens to run a local service on that port (the readiness probe then reads
    that service's 404 and reports the server as not up).
    """
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]



class TransportRegressionTest(unittest.TestCase):
    def test_http_transport_is_stateless(self):
        import weknora_mcp_server as srv
        from mcp.server import MCPServer

        probe = MCPServer("probe")
        probe.streamable_http_app(
            host="127.0.0.1", stateless_http=srv.STREAMABLE_HTTP_STATELESS
        )
        self.assertTrue(probe.session_manager.stateless)

    def test_sse_message_path_matches_legacy_mount(self):
        import weknora_mcp_server as srv
        from mcp.server import MCPServer
        from starlette.routing import Mount, Route

        probe = MCPServer("probe")
        app = probe.sse_app(host="127.0.0.1", message_path=srv.SSE_MESSAGE_PATH)
        mount_paths = [
            route.path
            for route in app.routes
            if isinstance(route, (Mount, Route))
        ]
        self.assertIn("/sse", mount_paths)
        self.assertIn(
            srv.SSE_MESSAGE_PATH.rstrip("/"),
            {path.rstrip("/") for path in mount_paths},
        )

    def test_weknora_client_session_is_thread_local(self):
        from weknora_mcp_server import WeKnoraClient

        client = WeKnoraClient("http://localhost:8080/api/v1", "test-key")
        barrier = threading.Barrier(2)
        sessions: dict[str, object] = {}

        def worker(name: str) -> None:
            barrier.wait()
            sessions[name] = client.session

        threads = [
            threading.Thread(target=worker, args=(name,))
            for name in ("a", "b")
        ]
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join()

        self.assertEqual(len(sessions), 2)
        self.assertIsNot(sessions["a"], sessions["b"])


class StdioToolsListTest(unittest.TestCase):
    def test_tools_list_includes_wiki_graph(self):
        async def _run() -> list[str]:
            from mcp import ClientSession, StdioServerParameters
            from mcp.client.stdio import stdio_client

            params = StdioServerParameters(
                command=sys.executable,
                args=[str(MCP_SERVER_DIR / "weknora_mcp_server.py")],
                env={
                    **os.environ,
                    "WEKNORA_API_KEY": "test-key",
                },
            )
            async with stdio_client(params) as (read, write):
                async with ClientSession(read, write) as session:
                    await session.initialize()
                    tools = await session.list_tools()
                    return [tool.name for tool in tools.tools]

        names = asyncio.run(_run())
        self.assertEqual(len(names), 32)
        self.assertIn("wiki_graph", names)


class HttpStatelessSmokeTest(unittest.TestCase):
    def test_initialize_does_not_require_mcp_session_id(self):
        import time

        port = _free_port()
        env = {
            **os.environ,
            "MCP_SERVER_AUTH_TOKEN": "test-token",
            "WEKNORA_API_KEY": "test-key",
        }
        proc = subprocess.Popen(
            [
                sys.executable,
                "weknora_mcp_server.py",
                "--transport",
                "http",
                "--host",
                "127.0.0.1",
                "--port",
                str(port),
            ],
            cwd=MCP_SERVER_DIR,
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        try:
            deadline = time.time() + 10
            while time.time() < deadline:
                probe = subprocess.run(
                    [
                        "curl",
                        "-s",
                        "-D",
                        "-",
                        "-o",
                        NULL_SINK,
                        "-X",
                        "POST",
                        f"http://127.0.0.1:{port}/mcp",
                        "-H",
                        "Authorization: Bearer test-token",
                        "-H",
                        "Content-Type: application/json",
                        "-H",
                        "Accept: application/json, text/event-stream",
                        "-d",
                        (
                            '{"jsonrpc":"2.0","id":1,"method":"initialize",'
                            '"params":{"protocolVersion":"2025-03-26",'
                            '"capabilities":{},"clientInfo":{"name":"t","version":"1"}}}'
                        ),
                    ],
                    capture_output=True,
                    text=True,
                )
                if probe.returncode == 0 and "HTTP/" in probe.stdout:
                    break
                time.sleep(0.2)
            else:
                self.fail("HTTP server did not become ready in time")

            headers = probe.stdout.lower()
            self.assertIn("200 ok", headers)
            self.assertNotIn("mcp-session-id:", headers)
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()


if __name__ == "__main__":
    unittest.main()
