"""Test local development configuration without starting Docker or Go.

Run with: python3 scripts/test_dev.py
"""

import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]


class DevScriptTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="weknora-dev-test-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        (self.root / "scripts").mkdir()
        (self.root / "bin").mkdir()
        shutil.copy2(ROOT / "scripts/dev.sh", self.root / "scripts/dev.sh")
        (self.root / ".env").write_text("DB_DRIVER=postgres\n")

        # Replace only process boundaries; run the real script and env loader.
        self.stub("docker", "exit 0\n")
        self.stub("go", "exit 99\n")
        self.stub("nc", "exit 0\n")
        self.stub("air", """
for name in DB_HOST DB_PORT REDIS_ADDR DOCREADER_ADDR MINIO_ENDPOINT MILVUS_ADDRESS QDRANT_PORT; do
    printf '%s=%s\\n' "$name" "${!name}"
done
""")

    def stub(self, name, body):
        path = self.root / "bin" / name
        path.write_text("#!/bin/bash\n" + body)
        path.chmod(0o755)

    def configure(self, values):
        (self.root / ".env.local").write_text(
            "".join(f"{name}={value}\n" for name, value in values.items())
        )

    def run_script(self, *arguments):
        result = subprocess.run(
            ["/bin/bash", str(self.root / "scripts/dev.sh"), *arguments],
            cwd=self.root,
            env={"PATH": str(self.root / "bin") + os.pathsep + os.defpath},
            capture_output=True,
            text=True,
            timeout=10,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(result.stderr, "")
        return result.stdout

    def app_environment(self):
        return dict(
            line.split("=", 1)
            for line in self.run_script("app").splitlines()
            if line.startswith(("DB_", "REDIS_", "DOCREADER_", "MINIO_", "MILVUS_", "QDRANT_"))
        )

    def assert_default_local_endpoints(self):
        actual = self.app_environment()
        self.assertEqual(actual["DB_HOST"], "127.0.0.1")
        self.assertEqual(actual["REDIS_ADDR"], "127.0.0.1:6379")
        self.assertEqual(actual["DOCREADER_ADDR"], "127.0.0.1:50051")
        self.assertEqual(actual["MINIO_ENDPOINT"], "127.0.0.1:9000")
        self.assertEqual(actual["MILVUS_ADDRESS"], "127.0.0.1:19530")

    def test_backend_uses_default_local_endpoints(self):
        self.assert_default_local_endpoints()

    def test_backend_uses_custom_host_ports_from_local_overrides(self):
        (self.root / ".env").write_text("DB_DRIVER=postgres\nREDIS_PORT=6380\n")
        self.configure({
            "DB_PORT": "55432",
            "REDIS_PORT": "16379",
            "DOCREADER_PORT": "55051",
            "MINIO_PORT": "19000",
            "MILVUS_PORT": "29530",
            "QDRANT_PORT": "16334",
        })
        actual = self.app_environment()
        self.assertEqual(actual["DB_PORT"], "55432")
        self.assertEqual(actual["REDIS_ADDR"], "127.0.0.1:16379")
        self.assertEqual(actual["DOCREADER_ADDR"], "127.0.0.1:55051")
        self.assertEqual(actual["MINIO_ENDPOINT"], "127.0.0.1:19000")
        self.assertEqual(actual["MILVUS_ADDRESS"], "127.0.0.1:29530")
        self.assertEqual(actual["QDRANT_PORT"], "16334")

    def test_backend_uses_defaults_for_empty_ports(self):
        self.configure({
            "REDIS_PORT": "",
            "DOCREADER_PORT": "",
            "MINIO_PORT": "",
            "MILVUS_PORT": "",
        })
        self.assert_default_local_endpoints()

    def test_backend_preserves_explicit_remote_endpoints(self):
        self.configure({
            "DEV_REMOTE_HOST": "dev.example.invalid",
            "DB_HOST": "db.example.invalid",
            "REDIS_ADDR": "redis.example.invalid:16379",
            "DOCREADER_ADDR": "reader.example.invalid:55051",
            "MINIO_ENDPOINT": "storage.example.invalid:19000",
            "MILVUS_ADDRESS": "vectors.example.invalid:29530",
        })
        actual = self.app_environment()
        self.assertEqual(actual["DB_HOST"], "db.example.invalid")
        self.assertEqual(actual["REDIS_ADDR"], "redis.example.invalid:16379")
        self.assertEqual(actual["DOCREADER_ADDR"], "reader.example.invalid:55051")
        self.assertEqual(actual["MINIO_ENDPOINT"], "storage.example.invalid:19000")
        self.assertEqual(actual["MILVUS_ADDRESS"], "vectors.example.invalid:29530")

    def test_start_displays_default_service_ports(self):
        output = self.run_script("start", "--no-langfuse", "--minio", "--qdrant")
        self.assertIn("PostgreSQL:    localhost:5432", output)
        self.assertIn("Redis:         localhost:6379", output)
        self.assertIn("DocReader:     localhost:50051", output)
        self.assertIn("MinIO:         localhost:9000 (Console: localhost:9001)", output)
        self.assertIn("Qdrant:        localhost:6333 (gRPC: localhost:6334)", output)

    def test_start_displays_custom_service_ports(self):
        self.configure({
            "DB_PORT": "55432",
            "REDIS_PORT": "16379",
            "DOCREADER_PORT": "55051",
            "MINIO_PORT": "19000",
            "MINIO_CONSOLE_PORT": "19001",
            "QDRANT_REST_PORT": "16333",
            "QDRANT_PORT": "16334",
        })
        output = self.run_script("start", "--no-langfuse", "--minio", "--qdrant")
        self.assertIn("PostgreSQL:    localhost:55432", output)
        self.assertIn("Redis:         localhost:16379", output)
        self.assertIn("DocReader:     localhost:55051", output)
        self.assertIn("MinIO:         localhost:19000 (Console: localhost:19001)", output)
        self.assertIn("Qdrant:        localhost:16333 (gRPC: localhost:16334)", output)


if __name__ == "__main__":
    unittest.main(verbosity=2)
