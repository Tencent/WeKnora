import io
import os
import struct
import unittest
import zipfile
from unittest.mock import patch

from docreader import config as docreader_config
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
        with patch.dict(os.environ, {}, clear=True):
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

    def test_oversized_entry_error_names_size_limit_setting_without_filename(self):
        data = io.BytesIO()
        secret_name = "word/media/secret_drawing.emf"
        with zipfile.ZipFile(data, "w", zipfile.ZIP_DEFLATED) as out:
            out.writestr(secret_name, b"x" * 20)
        payload = data.getvalue()

        with (
            patch.dict(os.environ, {}, clear=True),
            patch.object(limits, "MAX_ENTRY", 16),
            patch.object(limits, "MAX_TOTAL", 32),
        ):
            with self.assertRaises(ValueError) as ctx:
                limits.validate_archive(payload)
            msg = str(ctx.exception)
            self.assertIn("20 bytes", msg)
            self.assertIn("16 bytes", msg)
            self.assertIn(limits.ARCHIVE_MAX_ENTRY_BYTES_ENV, msg)
            self.assertNotIn(secret_name, msg)

        with (
            patch.dict(os.environ, {limits.ARCHIVE_MAX_ENTRY_BYTES_ENV: "24"}, clear=True),
            patch.object(limits, "MAX_ENTRY", 16),
            patch.object(limits, "MAX_TOTAL", 32),
        ):
            limits.validate_archive(payload)

    def test_env_invalid_falls_back_and_over_total_clamps(self):
        payload = sample()
        for bad in ("", "0", "-5", "abc"):
            with (
                self.subTest(bad=bad),
                patch.dict(os.environ, {limits.ARCHIVE_MAX_ENTRY_BYTES_ENV: bad}, clear=True),
                patch.object(limits, "MAX_ENTRY", 15),
                patch.object(limits, "MAX_TOTAL", 64),
            ):
                with self.assertRaisesRegex(ValueError, "exceeds limit \\(15 bytes\\)"):
                    limits.validate_archive(payload)

        with (
            patch.dict(os.environ, {limits.ARCHIVE_MAX_ENTRY_BYTES_ENV: "999999"}, clear=True),
            patch.object(limits, "MAX_ENTRY", 15),
            patch.object(limits, "MAX_TOTAL", 32),
        ):
            limits.validate_archive(payload)
            with patch.object(limits, "MAX_ENTRIES", 2):
                with self.assertRaises(ValueError):
                    limits.validate_archive(payload)
            with patch.object(limits, "MAX_DIRECTORY", 10):
                with self.assertRaises(ValueError):
                    limits.validate_archive(payload)

        with (
            patch.dict(os.environ, {limits.ARCHIVE_MAX_ENTRY_BYTES_ENV: "999999"}, clear=True),
            patch.object(limits, "MAX_ENTRY", 15),
            patch.object(limits, "MAX_TOTAL", 31),
        ):
            with self.assertRaisesRegex(ValueError, "expanded size"):
                limits.validate_archive(payload)

    def test_unsupported_compression_has_distinct_error(self):
        data = bytearray(sample())
        cd_pos = data.index(b"PK\x01\x02")
        struct.pack_into("<H", data, cd_pos + 10, 12)
        with self.assertRaises(ValueError) as ctx:
            limits.validate_archive(bytes(data))
        msg = str(ctx.exception)
        self.assertIn("Unsupported ZIP compression method (12)", msg)
        self.assertNotIn(limits.ARCHIVE_MAX_ENTRY_BYTES_ENV, msg)

    def test_exact_boundary_stored_entry_and_config_fallback(self):
        stored = io.BytesIO()
        with zipfile.ZipFile(stored, "w", zipfile.ZIP_STORED) as out:
            out.writestr("raw.bin", b"z" * 20)
        payload = stored.getvalue()

        with (
            patch.dict(os.environ, {limits.ARCHIVE_MAX_ENTRY_BYTES_ENV: "20"}, clear=True),
            patch.object(limits, "MAX_ENTRY", 16),
            patch.object(limits, "MAX_TOTAL", 32),
        ):
            limits.validate_archive(payload)

        with (
            patch.dict(os.environ, {limits.ARCHIVE_MAX_ENTRY_BYTES_ENV: "19"}, clear=True),
            patch.object(limits, "MAX_ENTRY", 16),
            patch.object(limits, "MAX_TOTAL", 32),
        ):
            with self.assertRaisesRegex(ValueError, "20 bytes.*19 bytes"):
                limits.validate_archive(payload)

        with patch.dict(os.environ, {limits.ARCHIVE_MAX_ENTRY_BYTES_ENV: "19"}, clear=True):
            cfg = docreader_config.load_config()
        with (
            patch.dict(os.environ, {}, clear=True),
            patch.object(docreader_config, "CONFIG", cfg),
        ):
            with self.assertRaisesRegex(ValueError, "20 bytes.*19 bytes"):
                limits.validate_archive(payload)
