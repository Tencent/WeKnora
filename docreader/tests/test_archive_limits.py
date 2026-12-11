import io
import struct
import unittest
import zipfile
from unittest.mock import patch

from docreader.parser import archive_limits as limits
from docreader.parser.parser import Parser


def sample():
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w", zipfile.ZIP_DEFLATED) as out:
        out.writestr("a", b"a" * 16)
        out.writestr("b", b"b" * 16)
        out.writestr("empty", b"")
    return data.getvalue()


class ArchiveLimitsTest(unittest.TestCase):
    def test_limits_and_normal_documents(self):
        data = sample()
        limits.validate_archive(b"plain text")
        limits.validate_archive(data)
        for key, cap in (
            ("MAX_ENTRY", 15),
            ("MAX_TOTAL", 31),
            ("MAX_ENTRIES", 2),
            ("MAX_DIRECTORY", 10),
        ):
            with self.subTest(key=key), patch.object(limits, key, cap):
                with self.assertRaises(ValueError):
                    limits.validate_archive(data)
                with self.assertRaises(ValueError):
                    limits.read_converted(io.BytesIO(data))

    def test_underreported_size(self):
        data = bytearray(sample())
        struct.pack_into("<I", data, data.index(b"PK\x01\x02") + 24, 15)
        with self.assertRaises((ValueError, zipfile.BadZipFile)):
            limits.validate_archive(bytes(data))

    def test_before_dispatch_for_both_paths_even_with_wrong_extension(self):
        with patch.object(limits, "MAX_TOTAL", 31):
            for method in (Parser.parse_file, Parser.parse_file_stream):
                with self.assertRaisesRegex(ValueError, "expanded size"):
                    method(None, "image.png", "png", b"prefix" + sample())
