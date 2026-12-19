"""Run the Compose credential initializer against a published image.

v0.9.1 predates docreader/init_token.py, so the initializer must receive the
script from the checkout instead of assuming every pulled image contains it.
"""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
IMAGE = "wechatopenai/weknora-docreader:v0.9.1"


@unittest.skipUnless(shutil.which("docker"), "Docker Compose required")
class DocReaderAuthInitTest(unittest.TestCase):
    def test_initializer_runs_against_release_image_without_the_script(self):
        if subprocess.run(
            ["docker", "image", "inspect", IMAGE],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        ).returncode:
            self.skipTest(f"{IMAGE} is not available locally")

        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            shutil.copy(ROOT / "docker-compose.yml", tmp)
            shutil.copy(ROOT / ".env.example", tmp / ".env")
            script = tmp / "docreader" / "init_token.py"
            script.parent.mkdir()
            shutil.copy(ROOT / "docreader" / "init_token.py", script)

            result = subprocess.run(
                ["docker", "compose", "-f", "docker-compose.yml",
                 "config", "--format", "json"],
                cwd=tmp,
                env={
                    "PATH": os.environ["PATH"],
                    "HOME": os.environ["HOME"],
                    "WEKNORA_VERSION": IMAGE.rsplit(":", 1)[1],
                },
                check=True,
                capture_output=True,
                text=True,
            )
            service = json.loads(result.stdout)["services"]["docreader-auth-init"]
            self.assertEqual(service["image"], IMAGE)

            auth_dir = tmp / "auth"
            auth_dir.mkdir()
            args = ["docker", "run", "--rm", "--network", "none"]
            for volume in service.get("volumes", []):
                source = volume["source"]
                if volume["type"] == "bind":
                    source = tmp / source if not Path(source).is_absolute() else source
                    args += ["-v", f"{source}:{volume['target']}:ro"]
                else:
                    args += ["-v", f"{auth_dir}:{volume['target']}"]
            entrypoint = service["entrypoint"]
            args += ["--entrypoint", entrypoint[0], service["image"], *entrypoint[1:]]

            result = subprocess.run(args, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            token = (auth_dir / "token").read_text(encoding="ascii")
            self.assertEqual(len(token), 64)
            self.assertTrue(all(character in "0123456789abcdef" for character in token))


if __name__ == "__main__":
    unittest.main()
