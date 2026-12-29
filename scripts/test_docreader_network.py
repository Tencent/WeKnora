"""Check the effective Compose topology with the optional hybrid parser enabled."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]


@unittest.skipUnless(shutil.which("docker"), "Docker Compose required")
class DocReaderNetworkTest(unittest.TestCase):
    def test_parser_network_membership(self):
        for dev in (False, True):
            with self.subTest(dev=dev), tempfile.TemporaryDirectory() as tmp:
                filename = "docker-compose.dev.yml" if dev else "docker-compose.yml"
                shutil.copy(ROOT / filename, tmp)
                shutil.copy(ROOT / ".env.example", Path(tmp) / ".env")
                result = subprocess.run(
                    ["docker", "compose", "-f", filename, "--profile", "*",
                     "config", "--format", "json"],
                    cwd=tmp, env={"PATH": os.environ["PATH"], "HOME": os.environ["HOME"]},
                    check=True, capture_output=True, text=True,
                )
                services = json.loads(result.stdout)["services"]
                network = "docreader-network-dev" if dev else "docreader-network"
                reader = services["docreader"]
                self.assertEqual(set(reader["networks"]), {network})
                members = {k for k, v in services.items() if network in v.get("networks", {})}
                expected = {"docreader", "odl-hybrid"}
                if dev:
                    self.assertEqual(reader["ports"][0]["host_ip"], "127.0.0.1")
                else:
                    expected.add("app")
                    self.assertFalse(reader.get("ports"))
                    self.assertTrue(reader["read_only"])
                    self.assertEqual(services["docreader-auth-init"]["network_mode"], "none")
                    for name in ("app", "docreader"):
                        self.assertTrue(any(
                            v["source"] == "docreader-auth" and v.get("read_only")
                            for v in services[name]["volumes"] if v.get("type") == "volume"
                        ))
                self.assertEqual(members, expected)


if __name__ == "__main__":
    unittest.main()
