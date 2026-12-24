"""Initialize the bundled Compose credential before either service starts."""

import os
import secrets
import tempfile
from pathlib import Path


def initialize(path: Path):
    if path.exists():
        if not path.read_text().strip():
            raise RuntimeError("Empty DocReader token file")
        return
    # Publish only complete keys, even if two initializers run concurrently.
    with tempfile.NamedTemporaryFile(dir=path.parent) as tmp:
        tmp.write(secrets.token_hex(32).encode("ascii"))
        tmp.flush()
        # The two consumers have different UIDs. Only these services mount
        # this private volume, both read-only.
        os.fchmod(tmp.fileno(), 0o444)
        try:
            os.link(tmp.name, path)
        except FileExistsError:
            pass


if __name__ == "__main__":
    initialize(Path("/run/docreader-auth/token"))
