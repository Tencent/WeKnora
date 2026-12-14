import os
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from unittest.mock import patch

import grpc

from docreader.auth import (
    AuthInterceptor,
    TLSConfigError,
    load_tls_credentials,
    server_token,
)
from docreader.init_token import initialize


class ServiceAuthTest(unittest.TestCase):
    def test_no_anonymous_default_or_one_way_tls_bypass(self):
        for env in (
            {},
            {"GRPC_TLS_ENABLED": "true"},
            {"GRPC_MTLS_REQUIRE_CLIENT_CERT": "true"},
        ):
            with (
                patch.dict(os.environ, env, clear=True),
                self.assertRaises(TLSConfigError),
            ):
                AuthInterceptor()

    def test_invalid_mtls_cannot_start_plaintext(self):
        env = {"GRPC_TLS_ENABLED": "true", "GRPC_MTLS_REQUIRE_CLIENT_CERT": "true"}
        with patch.dict(os.environ, env, clear=True):
            self.assertEqual(server_token(), "")
            with self.assertRaises(TLSConfigError):
                load_tls_credentials()

    def test_private_volume_is_stable_and_explicit_token_wins(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "token"
            with patch.dict(
                os.environ, {"DOCREADER_TOKEN_FILE": str(path)}, clear=True
            ):
                with self.assertRaises(FileNotFoundError):
                    server_token()
                initialize(path)
                first = server_token()
                self.assertEqual(len(first), 64)
                initialize(path)
                self.assertEqual(server_token(), first)
                os.environ["GRPC_AUTH_TOKEN"] = "explicit"
                self.assertEqual(server_token(), "explicit")

    def test_both_rpc_shapes_require_the_correct_token(self):
        token = "test-only-credential"
        with patch.dict(os.environ, {"GRPC_AUTH_TOKEN": token}, clear=True):
            interceptor = AuthInterceptor()
        with ThreadPoolExecutor(max_workers=1) as pool:
            server = grpc.server(pool, interceptors=[interceptor])
            handlers = {
                "Read": grpc.unary_unary_rpc_method_handler(lambda req, ctx: b"ok"),
                "ReadStream": grpc.unary_stream_rpc_method_handler(
                    lambda req, ctx: iter([b"ok"])
                ),
            }
            server.add_generic_rpc_handlers(
                (grpc.method_handlers_generic_handler("test", handlers),)
            )
            port = server.add_insecure_port("127.0.0.1:0")
            server.start()
            try:
                with grpc.insecure_channel(f"127.0.0.1:{port}") as channel:
                    for call in (
                        lambda meta: channel.unary_unary("/test/Read")(
                            b"", metadata=meta, timeout=3
                        ),
                        lambda meta: next(
                            channel.unary_stream("/test/ReadStream")(
                                b"", metadata=meta, timeout=3
                            )
                        ),
                    ):
                        for meta in ([], [("authorization", "Bearer wrong")]):
                            with self.assertRaises(grpc.RpcError) as raised:
                                call(meta)
                            self.assertEqual(
                                raised.exception.code(), grpc.StatusCode.UNAUTHENTICATED
                            )
                        self.assertEqual(
                            call([("authorization", "Bearer " + token)]), b"ok"
                        )
            finally:
                server.stop(0).wait()
