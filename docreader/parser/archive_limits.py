"""Bound ZIP work before any parser (including format sniffers) sees the bytes."""

import io
import os
import struct
import zipfile
from copy import copy

from docreader import config as docreader_config
from docreader.config import (
    ARCHIVE_MAX_ENTRY_BYTES_ENV,
    DEFAULT_ARCHIVE_MAX_ENTRY_BYTES,
    MAX_ARCHIVE_TOTAL_BYTES,
    resolve_archive_max_entry_bytes,
)

MAX_ENTRIES = 8192
MAX_DIRECTORY = 4 << 20
MAX_ENTRY = DEFAULT_ARCHIVE_MAX_ENTRY_BYTES
MAX_TOTAL = MAX_ARCHIVE_TOTAL_BYTES
MAX_CONVERTED = 128 << 20


def _effective_max_entry() -> int:
    if ARCHIVE_MAX_ENTRY_BYTES_ENV in os.environ:
        return resolve_archive_max_entry_bytes(
            default=MAX_ENTRY, max_total=MAX_TOTAL
        )
    if MAX_ENTRY != DEFAULT_ARCHIVE_MAX_ENTRY_BYTES:
        return min(MAX_ENTRY, MAX_TOTAL)
    return min(docreader_config.CONFIG.archive_max_entry_bytes, MAX_TOTAL)


def validate_archive(content: bytes) -> None:
    # Look for the end record even in prefixed archives and mislabeled files.
    # Bound the central directory before ZipFile allocates one object per entry.
    end = content.rfind(b"PK\x05\x06", max(0, len(content) - (65536 + 22)))
    if end < 0:
        if content.startswith(b"PK\x03\x04"):
            raise ValueError("Incomplete ZIP archive")
        return
    if len(content) - end < 22:
        raise ValueError("Truncated ZIP directory")
    disk, start, on_disk, count, size = struct.unpack_from("<4HI", content, end + 4)
    # ZIP64 carries a second, independently sized directory. These small
    # document limits never require it. Reject split archives as well.
    if (
        disk
        or start
        or on_disk != count
        or count > MAX_ENTRIES
        or size > MAX_DIRECTORY
        or (end >= 20 and content[end - 20 : end - 16] == b"PK\x06\x07")
    ):
        raise ValueError("Unsupported or oversized ZIP directory")

    with zipfile.ZipFile(io.BytesIO(content)) as archive:
        entries = archive.infolist()
        if len(entries) != count or sum(e.file_size for e in entries) > MAX_TOTAL:
            raise ValueError("ZIP entry count or expanded size exceeds limit")
        for entry in entries:
            if entry.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED):
                raise ValueError(
                    f"Unsupported ZIP compression method ({entry.compress_type}); "
                    "only stored and deflated entries are supported"
                )
        max_entry = _effective_max_entry()
        for entry in entries:
            if entry.file_size > max_entry:
                raise ValueError(
                    f"ZIP entry uncompressed size ({entry.file_size} bytes) exceeds "
                    f"limit ({max_entry} bytes); set {ARCHIVE_MAX_ENTRY_BYTES_ENV} "
                    f"to raise it (up to {MAX_TOTAL} bytes)"
                )
        total = 0
        for entry in entries:
            # ZipExtFile normally stops at the *claimed* size. Probe one byte
            # further and compare, including for entries claiming zero bytes.
            probe = copy(entry)
            probe.file_size += 1
            actual = 0
            with archive.open(probe) as stream:
                while chunk := stream.read(65536):
                    actual += len(chunk)
                    total += len(chunk)
                    if actual > entry.file_size or total > MAX_TOTAL:
                        raise ValueError("ZIP expanded size exceeds limit")
            if actual != entry.file_size:
                raise ValueError("Incorrect ZIP entry size")


def read_converted(stream) -> bytes:
    content = stream.read(MAX_CONVERTED + 1)
    if len(content) > MAX_CONVERTED:
        raise ValueError("Converted document exceeds size limit")
    validate_archive(content)
    return content
