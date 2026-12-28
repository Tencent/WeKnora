import os
import unittest
from unittest.mock import patch

from docreader import config


class DocReaderConfigTest(unittest.TestCase):
    def test_parser_concurrency_defaults_are_conservative(self):
        with patch.dict(os.environ, {}, clear=True):
            cfg = config.load_config()

        self.assertEqual(cfg.markitdown_max_workers, 1)
        self.assertEqual(cfg.pdf_render_max_workers, 1)
        self.assertEqual(cfg.pdf_render_dpi, 200)
        self.assertEqual(cfg.pdf_jpeg_quality, 85)

    def test_loads_parser_concurrency_env(self):
        env = {
            "DOCREADER_MARKITDOWN_MAX_WORKERS": "3",
            "DOCREADER_PDF_RENDER_MAX_WORKERS": "2",
            "DOCREADER_PDF_RENDER_DPI": "180",
            "DOCREADER_PDF_JPEG_QUALITY": "85",
        }
        with patch.dict(os.environ, env):
            cfg = config.load_config()

        self.assertEqual(cfg.markitdown_max_workers, 3)
        self.assertEqual(cfg.pdf_render_max_workers, 2)
        self.assertEqual(cfg.pdf_render_dpi, 180)
        self.assertEqual(cfg.pdf_jpeg_quality, 85)

    def test_dump_config_includes_parser_limits(self):
        dumped = config.dump_config()

        self.assertIn("DOCREADER_MARKITDOWN_MAX_WORKERS", dumped)
        self.assertIn("DOCREADER_PDF_RENDER_MAX_WORKERS", dumped)
        self.assertIn("DOCREADER_PDF_RENDER_DPI", dumped)
        self.assertIn("DOCREADER_PDF_JPEG_QUALITY", dumped)

    def test_html_main_content_is_off_by_default(self):
        with patch.dict(os.environ, {}, clear=True):
            cfg = config.load_config()

        self.assertFalse(cfg.html_main_content)

    def test_loads_html_main_content_env(self):
        with patch.dict(os.environ, {"DOCREADER_HTML_MAIN_CONTENT": "true"}):
            cfg = config.load_config()

        self.assertTrue(cfg.html_main_content)

    def test_dump_config_includes_html_main_content(self):
        dumped = config.dump_config()

        self.assertIn("DOCREADER_HTML_MAIN_CONTENT", dumped)

    def test_preprocess_limits_are_independent_and_bounded(self):
        with patch.dict(os.environ, {"DOCREADER_GRPC_MAX_WORKERS": "8"}, clear=True):
            cfg = config.load_config()
        self.assertEqual(cfg.preprocess_max_workers, 1)
        self.assertEqual(cfg.preprocess_threads, 2)
        self.assertEqual(cfg.preprocess_timeout_seconds, 30)
        self.assertEqual(cfg.preprocess_memory_mb, 2048)
        self.assertEqual(cfg.preprocess_max_pixels, 16_000_000)
        self.assertEqual(cfg.preprocess_max_edge, 2000)
        self.assertEqual(cfg.preprocess_probe_edge, 2000)

    def test_preprocess_limits_cannot_be_disabled_by_invalid_values(self):
        for name in ("MAX_WORKERS", "THREADS", "TIMEOUT_SECONDS", "MEMORY_MB", "MAX_PIXELS", "MAX_EDGE", "PROBE_EDGE"):
            key = f"DOCREADER_PREPROCESS_{name}"
            for value in ("0", "-1", "invalid"):
                with self.subTest(key=key, value=value), patch.dict(os.environ, {key: value}, clear=True):
                    cfg = config.load_config()
                    self.assertGreater(getattr(cfg, f"preprocess_{name.lower()}"), 0)
            with self.subTest(key=key), patch.dict(os.environ, {key: "7"}, clear=True):
                self.assertEqual(getattr(config.load_config(), f"preprocess_{name.lower()}"), 7)
            self.assertIn(key, config.dump_config())

    def test_archive_max_entry_bytes_default_override_fallback_and_clamp(self):
        key = config.ARCHIVE_MAX_ENTRY_BYTES_ENV
        with patch.dict(os.environ, {}, clear=True):
            cfg = config.load_config()
        self.assertEqual(cfg.archive_max_entry_bytes, 64 << 20)
        with patch.object(config, "CONFIG", cfg):
            self.assertEqual(config.dump_config()[key], 64 << 20)

        custom = 100 << 20
        with patch.dict(os.environ, {key: str(custom)}, clear=True):
            cfg = config.load_config()
        self.assertEqual(cfg.archive_max_entry_bytes, custom)

        for bad in ("0", "-10", "invalid", "1_000", "+100", "\u0661\u0662\u0663"):
            with (
                self.subTest(bad=bad),
                patch.dict(os.environ, {key: bad}, clear=True),
                self.assertLogs(config.logger, level="WARNING"),
            ):
                self.assertEqual(config.load_config().archive_max_entry_bytes, 64 << 20)

        over_total = (256 << 20) + 1
        with (
            patch.dict(os.environ, {key: str(over_total)}, clear=True),
            self.assertLogs(config.logger, level="WARNING"),
        ):
            self.assertEqual(config.load_config().archive_max_entry_bytes, 256 << 20)


class FileSizeConfigTest(unittest.TestCase):
    def _load_file_size(self, env, expected_mb):
        with patch.dict(os.environ, env, clear=True):
            cfg = config.load_config()
        # The gRPC options still consume the converted byte count.
        self.assertEqual(cfg.grpc_max_file_size_mb, expected_mb * 1024 * 1024)
        return cfg

    def test_dump_reports_default_file_size_in_mb(self):
        cfg = self._load_file_size({}, 50)
        with patch.object(config, "CONFIG", cfg):
            self.assertEqual(config.dump_config()["DOCREADER_GRPC_MAX_FILE_SIZE_MB"], 50)

    def test_dump_reports_namespaced_file_size_in_mb(self):
        cfg = self._load_file_size({"DOCREADER_GRPC_MAX_FILE_SIZE_MB": "7"}, 7)
        with patch.object(config, "CONFIG", cfg):
            self.assertEqual(config.dump_config()["DOCREADER_GRPC_MAX_FILE_SIZE_MB"], 7)

    def test_dump_reports_legacy_file_size_in_mb(self):
        cfg = self._load_file_size({"MAX_FILE_SIZE_MB": "3"}, 3)
        with patch.object(config, "CONFIG", cfg):
            self.assertEqual(config.dump_config()["DOCREADER_GRPC_MAX_FILE_SIZE_MB"], 3)

    def test_startup_log_reports_file_size_in_mb(self):
        cfg = self._load_file_size({"DOCREADER_GRPC_MAX_FILE_SIZE_MB": "7"}, 7)
        with patch.object(config, "CONFIG", cfg), self.assertLogs(config.logger, level="INFO") as logs:
            config.print_config()
        self.assertIn("INFO:docreader.config:DOCREADER_GRPC_MAX_FILE_SIZE_MB=7", logs.output)


class ProxySecretDumpTest(unittest.TestCase):
    """The startup dump is logged, so a proxy password must not survive it."""

    ENV = {
        "DOCREADER_EXTERNAL_HTTP_PROXY": "http://alice:s3cret@proxy.local:8080",
        "DOCREADER_EXTERNAL_HTTPS_PROXY": "http://bob:hunter2pass@secure.local:8443",
    }

    def _dumped(self, **kwargs):
        with patch.dict(os.environ, self.ENV, clear=True):
            cfg = config.load_config()
        with patch.object(config, "CONFIG", cfg):
            return config.dump_config(**kwargs)

    def test_dump_hides_the_proxy_password_but_keeps_the_host(self):
        dumped = self._dumped()

        for key in ("DOCREADER_EXTERNAL_HTTP_PROXY", "DOCREADER_EXTERNAL_HTTPS_PROXY"):
            self.assertNotIn("s3cret", dumped[key])
            self.assertNotIn("hunter2pass", dumped[key])
        self.assertEqual(
            dumped["DOCREADER_EXTERNAL_HTTP_PROXY"], "http://alice:***@proxy.local:8080"
        )
        self.assertEqual(
            dumped["DOCREADER_EXTERNAL_HTTPS_PROXY"], "http://bob:***@secure.local:8443"
        )

    def test_dump_hides_api_key_username_without_password(self):
        key = "DOCREADER_EXTERNAL_HTTP_PROXY"
        for separator in (":", ""):
            raw = f"http://test-api-key{separator}@proxy.local:8011"
            with self.subTest(separator=separator), patch.dict(self.ENV, {key: raw}):
                self.assertEqual(self._dumped()[key], "http://***:***@proxy.local:8011")
                self.assertEqual(self._dumped(mask_secrets=False)[key], raw)

    def test_dump_can_still_return_the_raw_values_on_request(self):
        dumped = self._dumped(mask_secrets=False)

        self.assertEqual(
            dumped["DOCREADER_EXTERNAL_HTTP_PROXY"], self.ENV["DOCREADER_EXTERNAL_HTTP_PROXY"]
        )

    def test_dump_leaves_a_proxy_without_credentials_alone(self):
        with patch.dict(
            os.environ, {"DOCREADER_EXTERNAL_HTTP_PROXY": "http://proxy.local:8080"}, clear=True
        ):
            cfg = config.load_config()
        with patch.object(config, "CONFIG", cfg):
            dumped = config.dump_config()

        self.assertEqual(dumped["DOCREADER_EXTERNAL_HTTP_PROXY"], "http://proxy.local:8080")

    def test_startup_log_does_not_carry_the_proxy_password(self):
        with patch.dict(os.environ, self.ENV, clear=True):
            cfg = config.load_config()
        with patch.object(config, "CONFIG", cfg), self.assertLogs(
            config.logger, level="INFO"
        ) as logs:
            config.print_config()

        logged = "\n".join(logs.output)
        self.assertIn("DOCREADER_EXTERNAL_HTTP_PROXY=http://alice:***@proxy.local:8080", logged)
        self.assertNotIn("s3cret", logged)
        self.assertNotIn("hunter2pass", logged)


if __name__ == "__main__":
    unittest.main()
