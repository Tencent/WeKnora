"""Bound ZIP work before any parser (including format sniffers) sees the bytes."""

import io
import struct
import zipfile
from copy import copy

MAX_ENTRIES = 8192
MAX_DIRECTORY = 4 << 20
MAX_ENTRY = 64 << 20
MAX_TOTAL = 256 << 20
MAX_CONVERTED = 128 << 20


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
        if any(
            e.file_size > MAX_ENTRY
            or e.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)
            for e in entries
        ):
            raise ValueError("Oversized ZIP entry or unsupported compression")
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
