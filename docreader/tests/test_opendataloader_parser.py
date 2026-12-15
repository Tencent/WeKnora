"""Unit tests for OpenDataLoader parser helpers (no JVM required)."""

import dataclasses
import os
import sys
import tempfile
import unittest
from unittest import mock

from docreader.config import CONFIG
from docreader.parser.opendataloader_parser import (
    OpenDataLoaderParser,
    _apply_image_ref_aliases,
    _find_markdown_file,
    _list_image_refs,
    _load_referenced_images,
    _normalize_odl_image_url,
    _ping_hybrid,
    _referenced_image_refs,
    _rewrite_markdown_image_refs,
    _run_convert,
    opendataloader_available,
)


class OpenDataLoaderHelpersTest(unittest.TestCase):
    def test_hybrid_health_probe_blocks_private_url_before_request(self):
        with mock.patch(
            "docreader.parser.opendataloader_parser.is_ssrf_safe_url",
            return_value=(False, "restricted test address"),
        ), mock.patch("urllib.request.build_opener") as build_opener:
            ok, msg = _ping_hybrid("http://127.0.0.1:8080", retries=1)

        self.assertFalse(ok)
        self.assertIn("SSRF", msg)
        build_opener.assert_not_called()

    def test_convert_blocks_private_hybrid_url_at_final_sink(self):
        fake_module = mock.Mock()
        with mock.patch.dict(sys.modules, {"opendataloader_pdf": fake_module}):
            with self.assertRaisesRegex(RuntimeError, "SSRF"):
                _run_convert(
                    "/tmp/input.pdf",
                    "/tmp/output",
                    "/tmp/output/images",
                    overrides={
                        "odl_hybrid": "docling-fast",
                        "odl_hybrid_url": "http://169.254.169.254/latest/meta-data",
                    },
                )

        fake_module.convert.assert_not_called()

    def test_find_markdown_prefers_stem_match(self):
        with tempfile.TemporaryDirectory() as d:
            other = os.path.join(d, "other.md")
            target = os.path.join(d, "paper.md")
            with open(other, "w") as f:
                f.write("x")
            with open(target, "w") as f:
                f.write("# Title")
            self.assertEqual(_find_markdown_file(d, "paper"), target)

    def test_list_and_rewrite_images(self):
        with tempfile.TemporaryDirectory() as d:
            img_dir = os.path.join(d, "images")
            os.makedirs(img_dir)
            png = os.path.join(img_dir, "fig1.png")
            with open(png, "wb") as f:
                f.write(b"\x89PNG\r\n\x1a\n")
            ref_paths = _list_image_refs(d)
            self.assertEqual(ref_paths, {"images/fig1.png": png})
            md = "See ![fig](images/fig1.png) and ![alt](./fig1.png)."
            out, referenced = _referenced_image_refs(md, ref_paths)
            self.assertEqual(referenced, ["images/fig1.png"])
            self.assertIn("![fig](images/fig1.png)", out)
            self.assertIn("![alt](images/fig1.png)", out)
            self.assertEqual(_rewrite_markdown_image_refs(md, {"images/fig1.png": "e30="}), out)

    def test_load_referenced_images_dedupes_identical_content(self):
        with tempfile.TemporaryDirectory() as d:
            p1 = os.path.join(d, "w1.png")
            p2 = os.path.join(d, "w2.png")
            with open(p1, "wb") as f:
                f.write(b"watermark-bytes")
            with open(p2, "wb") as f:
                f.write(b"watermark-bytes")
            ref_paths = {"images/w1.png": p1, "images/w2.png": p2}
            images, dup_aliases, stats = _load_referenced_images(
                ["images/w1.png", "images/w2.png"],
                ref_paths,
                max_images=500,
                max_image_bytes=1 << 20,
                max_total_bytes=1 << 20,
            )
            self.assertEqual(list(images), ["images/w1.png"])
            self.assertEqual(dup_aliases, {"images/w2.png": "images/w1.png"})
            self.assertEqual(stats["kept"], 1)
            self.assertEqual(stats["deduped"], 1)
            md = "![a](images/w1.png)\n![b](images/w2.png)"
            out = _apply_image_ref_aliases(md, dup_aliases)
            self.assertEqual(out, "![a](images/w1.png)\n![b](images/w1.png)")

    def test_load_referenced_images_count_cap(self):
        with tempfile.TemporaryDirectory() as d:
            ref_paths = {}
            for i in range(3):
                p = os.path.join(d, f"f{i}.png")
                with open(p, "wb") as f:
                    f.write(bytes([i]) * 10)
                ref_paths[f"images/f{i}.png"] = p
            images, dup_aliases, stats = _load_referenced_images(
                list(ref_paths),
                ref_paths,
                max_images=2,
                max_image_bytes=1 << 20,
                max_total_bytes=1 << 20,
            )
            self.assertEqual(len(images), 2)
            self.assertEqual(dup_aliases, {})
            self.assertEqual(stats["kept"], 2)
            self.assertEqual(stats["skipped_cap"], 1)

    def test_load_referenced_images_total_budget_cap(self):
        with tempfile.TemporaryDirectory() as d:
            ref_paths = {}
            for i in range(2):
                p = os.path.join(d, f"f{i}.png")
                with open(p, "wb") as f:
                    f.write(b"x" * 600)
                ref_paths[f"images/f{i}.png"] = p
            images, dup_aliases, stats = _load_referenced_images(
                list(ref_paths),
                ref_paths,
                max_images=10,
                max_image_bytes=1 << 20,
                max_total_bytes=1000,
            )
            self.assertEqual(len(images), 1)
            self.assertEqual(stats["kept"], 1)
            self.assertEqual(stats["skipped_cap"], 1)

    def test_load_referenced_images_skips_oversize(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "big.png")
            with open(p, "wb") as f:
                f.write(b"y" * 2048)
            images, dup_aliases, stats = _load_referenced_images(
                ["images/big.png"],
                {"images/big.png": p},
                max_images=10,
                max_image_bytes=1024,
                max_total_bytes=1 << 20,
            )
            self.assertEqual(images, {})
            self.assertEqual(dup_aliases, {})
            self.assertEqual(stats["skipped_oversize"], 1)
            self.assertEqual(stats["kept"], 0)

    def test_unreferenced_images_are_not_loaded(self):
        with tempfile.TemporaryDirectory() as d:
            img_dir = os.path.join(d, "images")
            os.makedirs(img_dir)
            used = os.path.join(img_dir, "used.png")
            unused = os.path.join(img_dir, "unused.png")
            with open(used, "wb") as f:
                f.write(b"used")
            with open(unused, "wb") as f:
                f.write(b"unused")
            ref_paths = _list_image_refs(d)
            md = "![u](images/used.png)"
            text, referenced = _referenced_image_refs(md, ref_paths)
            self.assertEqual(referenced, ["images/used.png"])
            images, dup_aliases, stats = _load_referenced_images(
                referenced,
                ref_paths,
                max_images=500,
                max_image_bytes=1 << 20,
                max_total_bytes=1 << 20,
            )
            self.assertEqual(list(images), ["images/used.png"])
            self.assertEqual(dup_aliases, {})
            self.assertEqual(stats["referenced"], 1)
            self.assertEqual(stats["kept"], 1)

    def test_rewrite_odl_angle_bracket_and_entity_urls(self):
        images = {"images/imageFile1.png": "e30="}
        for md_in in (
            "![image 1](<images/imageFile1.png>)",
            "![image 1](&lt;images/imageFile1.png&gt;)",
        ):
            out = _rewrite_markdown_image_refs(md_in, images)
            self.assertEqual("![image 1](images/imageFile1.png)", out)

    def test_normalize_odl_image_url(self):
        self.assertEqual(
            _normalize_odl_image_url("&lt;images/imageFile2.png&gt;"),
            "images/imageFile2.png",
        )
        self.assertEqual(
            _normalize_odl_image_url("<images/imageFile2.png>"),
            "images/imageFile2.png",
        )

    def test_rewrite_skips_data_uris(self):
        md = "![x](data:image/png;base64,abc)"
        self.assertEqual(_rewrite_markdown_image_refs(md, {"images/a.png": "e30="}), md)


class OpenDataLoaderParserTest(unittest.TestCase):
    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_parse_reads_markdown_and_images(self, mock_convert, mock_avail):
        mock_avail.return_value = (True, "")

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            with open(md_path, "w") as f:
                f.write("# Hello\n\n![pic](images/pic.png)\n")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "pic.png"), "wb") as f:
                f.write(b"png")

        mock_convert.side_effect = fake_convert

        parser = OpenDataLoaderParser(file_name="doc.pdf", file_type="pdf")
        doc = parser.parse_into_text(b"%PDF-1.4 fake")
        self.assertIn("# Hello", doc.content)
        self.assertIn("images/pic.png", doc.content)
        self.assertIn("images/pic.png", doc.images)
        self.assertEqual(doc.metadata.get("parser_engine"), "opendataloader")

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_parse_dedupes_repeated_images(self, mock_convert, mock_avail):
        mock_avail.return_value = (True, "")

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            refs = ["images/w1.png", "images/w2.png", "images/fig.png"]
            with open(md_path, "w") as f:
                f.write("# Hello\n" + "".join(f"![i]({r})\n" for r in refs))
            os.makedirs(image_dir, exist_ok=True)
            payloads = {
                "w1.png": b"same-watermark",
                "w2.png": b"same-watermark",
                "fig.png": b"figure-bytes",
            }
            for name, payload in payloads.items():
                with open(os.path.join(image_dir, name), "wb") as f:
                    f.write(payload)

        mock_convert.side_effect = fake_convert

        parser = OpenDataLoaderParser(file_name="doc.pdf", file_type="pdf")
        doc = parser.parse_into_text(b"%PDF-1.4 fake")
        self.assertEqual(len(doc.images), 2)
        self.assertEqual(doc.content.count("![i](images/w1.png)"), 2)
        self.assertNotIn("images/w2.png", doc.images)

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_parse_truncates_oversized_content(self, mock_convert, mock_avail):
        mock_avail.return_value = (True, "")

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            with open(md_path, "w") as f:
                f.write("x" * 5000)

        mock_convert.side_effect = fake_convert
        capped = dataclasses.replace(CONFIG, odl_max_content_chars=100)
        with mock.patch(
            "docreader.parser.opendataloader_parser.CONFIG", capped
        ):
            parser = OpenDataLoaderParser(file_name="doc.pdf", file_type="pdf")
            doc = parser.parse_into_text(b"%PDF-1.4 fake")
        self.assertEqual(len(doc.content), 100)
        self.assertEqual(doc.metadata.get("parser_engine"), "opendataloader")

    @mock.patch("docreader.parser.opendataloader_parser.shutil.which", return_value=None)
    def test_availability_requires_java(self, _which):
        with mock.patch(
            "docreader.parser.opendataloader_parser._package_available",
            return_value=(True, ""),
        ):
            ok, msg = opendataloader_available()
        self.assertFalse(ok)
        self.assertIn("Java", msg)


if __name__ == "__main__":
    unittest.main()
