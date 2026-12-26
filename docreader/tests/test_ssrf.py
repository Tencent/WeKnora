import ipaddress
import os
import unittest
from unittest.mock import patch

from docreader.utils.ssrf import is_ssrf_safe_url, reset_ssrf_whitelist_cache_for_test


class TestSSRFValidation(unittest.TestCase):
    def setUp(self) -> None:
        self._env_patch = patch.dict(
            os.environ,
            {"SSRF_WHITELIST": "", "SSRF_WHITELIST_EXTRA": ""},
            clear=False,
        )
        self._env_patch.start()
        reset_ssrf_whitelist_cache_for_test()

    def tearDown(self) -> None:
        self._env_patch.stop()
        reset_ssrf_whitelist_cache_for_test()

    def _whitelist_only(self, whitelist: str, only: str) -> None:
        patcher = patch.dict(
            os.environ,
            {"SSRF_WHITELIST": whitelist, "SSRF_WHITELIST_EXTRA": "", "SSRF_DNS_WHITELIST_ONLY": only},
            clear=False,
        )
        patcher.start()
        self.addCleanup(patcher.stop)
        reset_ssrf_whitelist_cache_for_test()
        self.addCleanup(reset_ssrf_whitelist_cache_for_test)

    def test_whitelist_only_refuses_before_dns(self):
        self._whitelist_only("docs.internal", "true")
        safe, reason = is_ssrf_safe_url("https://outside.invalid/page")
        self.assertFalse(safe)
        self.assertIn("not in the SSRF whitelist", reason)
        self.assertNotIn("DNS resolution failed", reason)

    def test_whitelist_only_admits_whitelisted_host(self):
        self._whitelist_only("docs.internal", "true")
        safe, reason = is_ssrf_safe_url("https://docs.internal/page")
        self.assertTrue(safe, reason)

    def test_whitelist_only_off_leaves_validation_alone(self):
        self._whitelist_only("docs.internal", "false")
        safe, reason = is_ssrf_safe_url("http://127.0.0.1:8080/page")
        self.assertFalse(safe)
        self.assertNotIn("not in the SSRF whitelist", reason)

    def test_whitelist_only_unparsable_value_enables_it(self):
        self._whitelist_only("docs.internal", "yes")
        safe, reason = is_ssrf_safe_url("https://outside.invalid/page")
        self.assertFalse(safe)
        self.assertIn("not in the SSRF whitelist", reason)

    def test_blocks_loopback_ip(self):
        safe, reason = is_ssrf_safe_url("http://127.0.0.1:8080/page")
        self.assertFalse(safe)
        self.assertTrue(reason)

    def test_blocks_restricted_hostname(self):
        safe, reason = is_ssrf_safe_url("http://host.docker.internal/secret")
        self.assertFalse(safe)
        self.assertIn("restricted", reason)

    def test_blocks_metadata_host(self):
        safe, reason = is_ssrf_safe_url(
            "http://169.254.169.254/latest/meta-data/iam/security-credentials/"
        )
        self.assertFalse(safe)
        self.assertTrue(reason)

    def test_blocks_invalid_port(self):
        with patch(
            "docreader.utils.ssrf._resolve_host_ips",
            side_effect=AssertionError("DNS must not be queried for invalid ports"),
        ):
            for url in (
                "https://example.invalid:99999/path",
                "https://example.invalid:abc/path",
            ):
                with self.subTest(url=url):
                    safe, reason = is_ssrf_safe_url(url)
                    self.assertFalse(safe)
                    self.assertIn("invalid port", reason)

    def test_blocks_blocked_port_before_dns(self):
        with patch(
            "docreader.utils.ssrf._resolve_host_ips",
            side_effect=AssertionError("DNS must not be queried for blocked ports"),
        ):
            for url, port in (
                ("https://example.invalid:6379/secret", "6379"),
                ("http://example.invalid:5432/db", "5432"),
            ):
                with self.subTest(url=url):
                    safe, reason = is_ssrf_safe_url(url)
                    self.assertFalse(safe)
                    self.assertIn(f"port {port} is blocked", reason)

    def test_blocks_trailing_dot_restricted_hosts_before_dns(self):
        cases = (
            ("http://localhost./admin", "restricted"),
            ("http://metadata.google.internal./latest", "restricted"),
            ("http://db.local./status", "restricted"),
            ("http://169.254.169.254./latest", "direct IP address"),
            ("http://0177.0.0.1./", "IP-like hostname"),
            ("http://./admin", "no hostname"),
        )
        with patch(
            "docreader.utils.ssrf._resolve_host_ips",
            side_effect=AssertionError("DNS must not be queried for statically rejected hosts"),
        ):
            for url, expected in cases:
                with self.subTest(url=url):
                    safe, reason = is_ssrf_safe_url(url)
                    self.assertFalse(safe)
                    self.assertIn(expected, reason)

    def test_allows_public_trailing_dot_host_and_standard_port(self):
        with patch(
            "docreader.utils.ssrf._resolve_host_ips",
            return_value=((ipaddress.ip_address("93.184.216.34"),), None),
        ):
            for url in (
                "https://example.com./article",
                "https://example.com:443/article",
            ):
                with self.subTest(url=url):
                    safe, reason = is_ssrf_safe_url(url)
                    self.assertTrue(safe, reason)
                    self.assertEqual(reason, "")

    def test_blocks_ipv4_mapped_private_ipv6_resolution(self):
        with patch(
            "docreader.utils.ssrf._resolve_host_ips",
            return_value=((ipaddress.ip_address("::ffff:127.0.0.1"),), None),
        ):
            safe, reason = is_ssrf_safe_url("https://example.invalid/path")
        self.assertFalse(safe)
        self.assertIn("restricted", reason)

    def test_blocks_local_use_nat64(self):
        for address in ('64:ff9b:1::', '64:ff9b:1::a9fe:a9fe',
                        '64:ff9b:1::808:808', '64:ff9b:1:ffff:ffff:ffff:ffff:ffff'):
            with self.subTest(address=address), patch(
                'docreader.utils.ssrf._resolve_host_ips',
                return_value=((ipaddress.ip_address(address),), None),
            ):
                safe, reason = is_ssrf_safe_url('https://example.invalid/path')
                self.assertFalse(safe)
                self.assertIn('restricted', reason)

    def test_allows_public_https(self):
        safe, reason = is_ssrf_safe_url("https://example.com/article")
        self.assertTrue(safe, reason)
        self.assertEqual(reason, "")


if __name__ == "__main__":
    unittest.main()
