"""LibreOffice helpers for normalizing legacy or unusual Excel uploads."""

from __future__ import annotations

import io
import logging
import os
import subprocess
import tempfile
import time
from pathlib import Path
from typing import Optional

from docreader.parser.office_process import SandboxExecutor

logger = logging.getLogger(__name__)

_XLS_MAGIC = b"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"
_ZIP_MAGIC = b"PK\x03\x04"


def detect_excel_format(content: bytes) -> str | None:
    """Return pandas/excel format id: xlsx, xls, xlsb, ods, or None."""
    if not content:
        return None

    from pandas.io.excel._base import inspect_excel_format

    # pandas 3 refuses raw bytes ("Expected file path name or file-like
    # object"), and setup.py only floors pandas at 2.x, so the workbook has to
    # travel as a file-like object the newer versions still accept.
    ext = inspect_excel_format(content_or_path=io.BytesIO(content))
    if ext in ("xlsx", "xls", "xlsb", "ods"):
        return ext
    if ext == "zip":
        return "xlsx"

    if content.startswith(_ZIP_MAGIC):
        return "xlsx"
    if len(content) >= len(_XLS_MAGIC) and content.startswith(_XLS_MAGIC):
        return "xls"
    return None


def engine_for_format(ext: str | None) -> str:
    if ext == "xls":
        return "xlrd"
    if ext in ("xlsx", "xlsb"):
        return "openpyxl"
    if ext == "ods":
        return "odf"
    return "openpyxl"


def convert_excel_to_xlsx_bytes(content: bytes, suffix: str = ".xlsx") -> bytes | None:
    """Only send recognizable spreadsheet containers to LibreOffice."""
    if suffix not in (".xls", ".xlsx", ".et", ".ods"):
        return None
    if not content.startswith((_XLS_MAGIC, _ZIP_MAGIC)):
        return None
    soffice = find_soffice()
    if not soffice:
        return None

    from docreader.parser.archive_limits import read_converted

    max_attempts = 3
    for attempt in range(1, max_attempts + 1):
        with tempfile.TemporaryDirectory() as temp_dir, tempfile.TemporaryDirectory() as profile_dir:
            # LibreOffice writes the converted file under the input's basename
            # into --outdir. Converting source.xlsx to xlsx with both in the
            # same directory would overwrite its own input and fail
            # (SfxBaseModel::impl_store "Please verify input parameters"),
            # so the input lives in a nested directory and the output name
            # (source.xlsx in temp_dir) never collides.
            input_dir = os.path.join(temp_dir, "input")
            os.makedirs(input_dir, exist_ok=True)
            src = os.path.join(input_dir, f"source{suffix}")
            with open(src, "wb") as handle:
                handle.write(content)

            user_installation = Path(profile_dir).as_uri()
            cmd = [
                soffice,
                "--headless",
                f"-env:UserInstallation={user_installation}",
                "--convert-to",
                "xlsx",
                "--outdir",
                temp_dir,
                src,
            ]
            try:
                _, stderr, returncode = SandboxExecutor(default_timeout=120).execute_in_sandbox(cmd)
            except (OSError, RuntimeError) as exc:
                logger.warning("LibreOffice convert failed to start: %s", exc)
                return None

            if returncode != 0:
                stderr = stderr.decode("utf-8", errors="ignore")
                logger.warning(
                    "LibreOffice convert failed (attempt %s/%s): %s",
                    attempt,
                    max_attempts,
                    stderr,
                )
                if attempt < max_attempts:
                    time.sleep(0.5 * attempt)
                    continue
                return None

            for name in os.listdir(temp_dir):
                if name.endswith(".xlsx") and os.path.join(temp_dir, name) != src:
                    with open(os.path.join(temp_dir, name), "rb") as handle:
                        converted = read_converted(handle)
                    logger.info(
                        "Converted spreadsheet via LibreOffice (%s -> xlsx, %d bytes)",
                        suffix,
                        len(converted),
                    )
                    return converted

            if attempt < max_attempts:
                time.sleep(0.5 * attempt)
    return None


def normalize_excel_bytes(content: bytes, file_type: str | None = None) -> bytes:
    """Reject unrecognized bytes instead of guessing a native import filter."""
    ext = detect_excel_format(content)
    if ext is not None:
        return content

    raise ValueError(
        "Unrecognized Excel file format; the file may be corrupt, encrypted, "
        "or not a spreadsheet"
    )


def find_soffice() -> Optional[str]:
    possible_paths = [
        "/usr/bin/soffice",
        "/usr/lib/libreoffice/program/soffice",
        "/opt/libreoffice25.2/program/soffice",
        "/Applications/LibreOffice.app/Contents/MacOS/soffice",
        "C:\\Program Files\\LibreOffice\\program\\soffice.exe",
        "C:\\Program Files (x86)\\LibreOffice\\program\\soffice.exe",
    ]
    for path in possible_paths:
        if path and os.path.exists(path):
            return path

    result = subprocess.run(["which", "soffice"], capture_output=True, text=True)
    if result.returncode == 0 and result.stdout.strip():
        return result.stdout.strip()
    return None
