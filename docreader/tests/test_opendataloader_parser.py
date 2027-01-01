"""Tests for OpenDataLoader parser (no JVM required)."""

import dataclasses
import io
import os
import random
import sys
import tempfile
import unittest
from unittest import mock

from PIL import Image

import docreader.parser.opendataloader_parser as odl_mod
from docreader.config import CONFIG, dump_config, load_config
from docreader.parser.opendataloader_parser import (
    OpenDataLoaderParser,
    _find_markdown_file,
    _list_image_refs,
    _normalize_odl_image_url,
    _ping_hybrid,
    _referenced_image_refs,
    _rewrite_markdown_image_refs,
    _run_convert,
    opendataloader_available,
)


def _png_bytes(width: int, height: int, color=(40, 120, 200)) -> bytes:
    buf = io.BytesIO()
    Image.new("RGB", (width, height), color).save(buf, format="PNG")
    return buf.getvalue()


def _noisy_png_bytes(width: int, height: int, seed: int) -> bytes:
    buf = io.BytesIO()
    raw = random.Random(seed).randbytes(width * height * 3)
    Image.frombytes("RGB", (width, height), raw).save(buf, format="PNG", compress_level=1)
    return buf.getvalue()


class OpenDataLoaderHelpersTest(unittest.TestCase):
    def test_hybrid_health_probe_blocks_private_url_before_request(self):
        with mock.patch.object(
            odl_mod, "checked_address_sync", side_effect=ValueError("restricted test address"),
        ), mock.patch.object(odl_mod.urllib3, "HTTPConnectionPool") as pool:
            ok, msg = _ping_hybrid("http://127.0.0.1:8080", retries=1)
        self.assertFalse(ok)
        self.assertIn("SSRF", msg)
        pool.assert_not_called()

    def test_hybrid_health_probe_pins_https_address(self):
        with mock.patch.object(
            odl_mod, "checked_address_sync", return_value=("192.0.2.5", 8443),
        ) as resolve, mock.patch.object(odl_mod.urllib3, "HTTPSConnectionPool") as pool:
            request = pool.return_value.urlopen
            request.return_value.__enter__.return_value.status = 200
            self.assertEqual(_ping_hybrid("https://example.org:8443/odl/"), (True, ""))
            resolve.assert_called_once_with("https://example.org:8443/odl/health")
            pool.assert_called_once_with(
                "192.0.2.5", 8443, server_hostname="example.org", assert_hostname="example.org",
            )
            self.assertEqual(request.call_args.args, ("GET", "/odl/health"))
            self.assertEqual(request.call_args.kwargs["headers"]["Host"], "example.org:8443")
            self.assertFalse(request.call_args.kwargs["redirect"])

    def test_hybrid_health_probe_rejects_ambiguous_base_urls(self):
        with mock.patch.object(odl_mod, "checked_address_sync") as resolve:
            for value in ("https://example.org/?key=x", "http://user@example.org", "https://example.org/#x"):
                self.assertFalse(_ping_hybrid(value, retries=1)[0])
            resolve.assert_not_called()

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
            out, referenced, ref_counts = _referenced_image_refs(md, ref_paths)
            self.assertEqual(referenced, ["images/fig1.png"])
            self.assertEqual(ref_counts, {"images/fig1.png": 2})
            self.assertIn("![fig](images/fig1.png)", out)
            self.assertIn("![alt](images/fig1.png)", out)
            self.assertEqual(
                _rewrite_markdown_image_refs(md, {"images/fig1.png": "e30="}), out
            )

    def test_rewrite_handles_html_img_and_spaced_unicode_paths(self):
        refs = ["images/内部 图1.png", "images/table_pic.png"]
        md = (
            'Intro ![图1](<images/内部 图1.png> "caption")\n'
            '<table><tr><td><img alt="t" src="./table_pic.png"/></td></tr></table>'
        )
        out, referenced, ref_counts = _referenced_image_refs(md, refs)
        self.assertEqual(referenced, ["images/内部 图1.png", "images/table_pic.png"])
        self.assertEqual(ref_counts, {"images/内部 图1.png": 1, "images/table_pic.png": 1})
        self.assertIn("![图1](images/内部 图1.png)", out)
        self.assertIn('<img alt="t" src="images/table_pic.png"/>', out)

    def test_numbered_fallback_is_o1_on_large_index(self):
        refs = [f"images/imageFile{i}.png" for i in range(1, 3001)]
        # Reference jpg spellings that miss exact aliases and hit numbered fallback.
        md = "\n".join(f"![img {i}](images/imageFile{i}.jpg)" for i in range(1, 3001))
        with mock.patch.object(
            odl_mod, "_numbered_image_index", wraps=odl_mod._numbered_image_index
        ) as spy_index:
            out, referenced, _ = _referenced_image_refs(md, refs)
        self.assertEqual(spy_index.call_count, 1)
        self.assertEqual(len(referenced), 3000)
        self.assertIn("![img 3000](images/imageFile3000.png)", out)

        # Gap-numbered positional fallback (ordered[num - 1])
        gap_out, gap_refs, _ = _referenced_image_refs(
            "![second](images/imageFile2.jpg)",
            ["images/imageFile10.png", "images/imageFile20.png"],
        )
        self.assertEqual(gap_refs, ["images/imageFile20.png"])
        self.assertEqual(gap_out, "![second](images/imageFile20.png)")

    def test_config_validates_odl_caps_and_dumps_keys(self):
        env = {
            "DOCREADER_ODL_MAX_IMAGES": "0",
            "DOCREADER_ODL_MAX_IMAGE_MB": "-5",
            "DOCREADER_ODL_MAX_TOTAL_IMAGE_MB": "abc",
            "DOCREADER_ODL_REPEAT_IMAGE_THRESHOLD": "-3",
            "DOCREADER_ODL_MAX_CONTENT_CHARS": "-10",
        }
        with mock.patch.dict(os.environ, env, clear=False):
            cfg = load_config()
        self.assertEqual(cfg.odl_max_images, 500)
        self.assertEqual(cfg.odl_max_image_mb, 10)
        self.assertEqual(cfg.odl_max_total_image_mb, 100)
        self.assertEqual(cfg.odl_repeat_image_threshold, 0)
        self.assertEqual(cfg.odl_max_content_chars, 0)

        custom_env = {
            "DOCREADER_ODL_MAX_IMAGES": "250",
            "DOCREADER_ODL_MAX_IMAGE_MB": "4",
            "DOCREADER_ODL_MAX_TOTAL_IMAGE_MB": "40",
            "DOCREADER_ODL_REPEAT_IMAGE_THRESHOLD": "6",
            "DOCREADER_ODL_MAX_CONTENT_CHARS": "12345",
        }
        with mock.patch.dict(os.environ, custom_env, clear=False):
            custom_cfg = load_config()
        with mock.patch("docreader.config.CONFIG", custom_cfg):
            dumped = dump_config()
        self.assertEqual(dumped["DOCREADER_ODL_MAX_IMAGES"], 250)
        self.assertEqual(dumped["DOCREADER_ODL_MAX_IMAGE_MB"], 4)
        self.assertEqual(dumped["DOCREADER_ODL_MAX_TOTAL_IMAGE_MB"], 40)
        self.assertEqual(dumped["DOCREADER_ODL_REPEAT_IMAGE_THRESHOLD"], 6)
        self.assertEqual(dumped["DOCREADER_ODL_MAX_CONTENT_CHARS"], 12345)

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
    def test_small_fragments_and_watermarks_do_not_starve_real_figures(
        self, mock_convert, mock_avail
    ):
        """Issue #7012: tiny split elements and per-page watermarks must not
        exhaust max_images or leave thousands of junk refs in markdown."""
        mock_avail.return_value = (True, "")
        watermark_png = _png_bytes(200, 80, (190, 190, 190))
        real_fig_1 = _png_bytes(200, 150, (10, 80, 200))
        real_fig_2 = _png_bytes(220, 160, (200, 80, 10))
        unreferenced_png = _png_bytes(200, 200, (10, 200, 80))

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            lines = ["# 内部技术文档\n"]
            # 12 distinct tiny 20x20 fragments before any real figure
            for i in range(12):
                name = f"tiny_{i}.png"
                with open(os.path.join(image_dir, name), "wb") as f:
                    f.write(_png_bytes(20, 20, (i * 15 % 255, 10, 10)))
                lines.append(f"![tiny {i}](<images/{name}>)\n\n")
            # 12 repeated per-page watermark files (same bytes, >= threshold=10)
            for i in range(12):
                name = f"wm_{i}.png"
                with open(os.path.join(image_dir, name), "wb") as f:
                    f.write(watermark_png)
                lines.append(f"![wm {i}](<images/{name}>)\n\n")
            # 2 real figures after all the noise
            with open(os.path.join(image_dir, "内部 图1.png"), "wb") as f:
                f.write(real_fig_1)
            with open(os.path.join(image_dir, "fig2.png"), "wb") as f:
                f.write(real_fig_2)
            # 1 unreferenced file on disk that must never be loaded
            with open(os.path.join(image_dir, "unused.png"), "wb") as f:
                f.write(unreferenced_png)
            lines.append("正文内容第一段。\n\n![图1](<images/内部 图1.png>)\n\n")
            lines.append('<table><tr><td><img src="images/fig2.png"/></td></tr></table>\n')
            with open(md_path, "w", encoding="utf-8") as f:
                f.write("".join(lines))

        mock_convert.side_effect = fake_convert
        capped = dataclasses.replace(
            CONFIG,
            odl_max_images=2,
            odl_repeat_image_threshold=10,
        )
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", capped):
            parser = OpenDataLoaderParser(file_name="内部.pdf", file_type="pdf")
            doc = parser.parse_into_text(b"%PDF-1.4 fake")

        self.assertEqual(sorted(doc.images.keys()), ["images/fig2.png", "images/内部 图1.png"])
        self.assertIn("![图1](images/内部 图1.png)", doc.content)
        self.assertIn('<img src="images/fig2.png"/>', doc.content)
        self.assertNotIn("tiny_", doc.content)
        self.assertNotIn("wm_", doc.content)
        self.assertNotIn("unused.png", doc.images)

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_total_byte_cap_oversize_and_zero_io_known_sizes_fast_path(
        self, mock_convert, mock_avail
    ):
        """Exercise total_bytes cap independently of count cap, oversize drop,
        dedup-before-cap aliasing, and zero-open fast skip for unseen sizes."""
        mock_avail.return_value = (True, "")
        png_600k = _noisy_png_bytes(450, 450, seed=1)  # ~608 KiB
        png_700k = _noisy_png_bytes(490, 490, seed=2)  # ~720 KiB (exceeds 1 MiB total)
        png_200k = _noisy_png_bytes(250, 250, seed=3)  # ~188 KiB (fits remaining budget)
        png_oversize = _noisy_png_bytes(620, 620, seed=4)  # > 1 MiB single-image cap
        self.assertGreater(len(png_600k), 500 * 1024)
        self.assertGreater(len(png_600k) + len(png_700k), 1 << 20)
        self.assertLess(len(png_600k) + len(png_200k), 1 << 20)
        self.assertGreater(len(png_oversize), 1 << 20)
        self.assertNotEqual(len(png_700k), len(png_600k))

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            files = {
                "a1.png": png_600k,
                "over_total.png": png_700k,
                "a2_dup.png": png_600k,
                "fits_tail.png": png_200k,
                "too_big.png": png_oversize,
            }
            for name, data in files.items():
                with open(os.path.join(image_dir, name), "wb") as f:
                    f.write(data)
            with open(md_path, "w", encoding="utf-8") as f:
                f.write(
                    "# Budget Report\n\n"
                    "![a1](images/a1.png)\n\n"
                    "![over](images/over_total.png)\n\n"
                    "![dup](images/a2_dup.png)\n\n"
                    "![tail](images/fits_tail.png)\n\n"
                    "![big](images/too_big.png)\n"
                )

        mock_convert.side_effect = fake_convert
        capped = dataclasses.replace(
            CONFIG,
            odl_max_images=10,
            odl_max_image_mb=1,
            odl_max_total_image_mb=1,
            odl_repeat_image_threshold=10,
        )
        hashed_names = []
        real_hash = odl_mod._hash_file

        def spy_hash(path):
            hashed_names.append(os.path.basename(path))
            return real_hash(path)

        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", capped), mock.patch.object(
            odl_mod, "_hash_file", side_effect=spy_hash
        ):
            parser = OpenDataLoaderParser(file_name="doc.pdf", file_type="pdf")
            doc = parser.parse_into_text(b"%PDF-1.4 fake")

        self.assertEqual(list(doc.images.keys()), ["images/a1.png", "images/fits_tail.png"])
        self.assertEqual(doc.content.count("(images/a1.png)"), 2)
        self.assertIn("![tail](images/fits_tail.png)", doc.content)
        self.assertNotIn("over_total.png", doc.content)
        self.assertNotIn("a2_dup.png", doc.content)
        self.assertNotIn("too_big.png", doc.content)
        # over_total.png (unseen size while over total budget) and too_big.png
        # (oversize) must be skipped without opening/hashing them.
        self.assertNotIn("over_total.png", hashed_names)
        self.assertNotIn("too_big.png", hashed_names)

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_html_img_decisions_aspect_boundaries_and_repeat_modes(
        self, mock_convert, mock_avail
    ):
        """Cover HTML <img> dedup/strip, 63x63 vs 64x20 boundary, 0-byte/duplicate
        tiny files, single-file repeat eviction, post-cap watermark eviction,
        and odl_repeat_image_threshold=0."""
        mock_avail.return_value = (True, "")
        tiny_63 = _png_bytes(63, 63, (10, 10, 10))
        banner_64x20 = _png_bytes(64, 20, (20, 140, 20))
        wm = _png_bytes(160, 80, (180, 180, 180))
        single_wm = _png_bytes(160, 80, (170, 170, 170))
        fig_after = _png_bytes(180, 120, (30, 60, 210))

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "empty.png"), "wb") as f:
                f.write(b"")
            with open(os.path.join(image_dir, "tiny1.png"), "wb") as f:
                f.write(tiny_63)
            with open(os.path.join(image_dir, "tiny2.png"), "wb") as f:
                f.write(tiny_63)
            with open(os.path.join(image_dir, "banner1.png"), "wb") as f:
                f.write(banner_64x20)
            with open(os.path.join(image_dir, "banner2.png"), "wb") as f:
                f.write(banner_64x20)
            with open(os.path.join(image_dir, "single_wm.png"), "wb") as f:
                f.write(single_wm)
            # 3 distinct watermark files -> hits repeat_threshold=3 AFTER max_images=2
            # is full (banner1 + wm1), freeing a slot for fig_after!
            for i in range(3):
                with open(os.path.join(image_dir, f"wm_{i}.png"), "wb") as f:
                    f.write(wm)
            with open(os.path.join(image_dir, "fig_after.png"), "wb") as f:
                f.write(fig_after)
            with open(md_path, "w", encoding="utf-8") as f:
                f.write(
                    "# Mixed HTML & Markdown\n\n"
                    '<img src="images/empty.png"/>\n'
                    '<img src="images/tiny1.png"/>\n'
                    '<img src="images/tiny2.png"/>\n'
                    "![b1](images/banner1.png)\n"
                    '<img alt="dup" src="images/banner2.png"/>\n'
                    + ("![s](images/single_wm.png)\n" * 3)
                    + "![w0](images/wm_0.png)\n"
                    + '<img src="images/wm_1.png"/>\n'
                    + '<img src="images/wm_2.png"/>\n'
                    + "![after](images/fig_after.png)\n"
                )

        mock_convert.side_effect = fake_convert
        capped = dataclasses.replace(
            CONFIG,
            odl_max_images=2,
            odl_repeat_image_threshold=3,
        )
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", capped):
            doc = OpenDataLoaderParser(file_name="mixed.pdf", file_type="pdf").parse_into_text(
                b"%PDF-1.4 fake"
            )

        # 64x20 banner survives (not < 64 on both axes), HTML duplicate rewrites to
        # banner1.png, single_wm (count=3) and wm_0..2 (post-cap eviction) are both
        # evicted/stripped, reclaiming a slot so fig_after is kept!
        self.assertEqual(list(doc.images.keys()), ["images/banner1.png", "images/fig_after.png"])
        self.assertIn('<img alt="dup" src="images/banner1.png"/>', doc.content)
        self.assertIn("![after](images/fig_after.png)", doc.content)
        for dropped in ("empty.png", "tiny1.png", "tiny2.png", "single_wm.png", "wm_0.png", "wm_1.png", "wm_2.png"):
            self.assertNotIn(dropped, doc.content)

        # With repeat_threshold=0, watermarks are deduplicated rather than evicted.
        no_evict = dataclasses.replace(
            CONFIG,
            odl_max_images=10,
            odl_repeat_image_threshold=0,
        )
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", no_evict):
            doc_no_evict = OpenDataLoaderParser(
                file_name="mixed.pdf", file_type="pdf"
            ).parse_into_text(b"%PDF-1.4 fake")
        self.assertIn("images/single_wm.png", doc_no_evict.images)
        self.assertIn("images/wm_0.png", doc_no_evict.images)
        self.assertEqual(doc_no_evict.content.count("images/wm_0.png"), 3)

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_truncation_handles_parenthesized_alt_html_and_parse_stream(
        self, mock_convert, mock_avail
    ):
        mock_avail.return_value = (True, "")
        fig1 = _png_bytes(160, 120, (10, 20, 30))
        fig2 = _png_bytes(160, 120, (40, 50, 60))
        created_dirs = []

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            created_dirs.append(output_dir)
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "fig1.png"), "wb") as f:
                f.write(fig1)
            with open(os.path.join(image_dir, "fig2.png"), "wb") as f:
                f.write(fig2)
            with open(md_path, "w", encoding="utf-8") as f:
                f.write(
                    "Intro ![图1 (系统架构)](images/fig1.png) "
                    'mid <img alt="t" src="images/fig2.png"/>'
                )

        mock_convert.side_effect = fake_convert

        # Cut right inside `![图1 (系统架构)](images/fig1.png)` AFTER the `)` in alt text.
        cut_in_paren_alt = dataclasses.replace(CONFIG, odl_max_content_chars=24)
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", cut_in_paren_alt):
            stream = OpenDataLoaderParser(
                file_name="paren.pdf", file_type="pdf"
            ).parse_stream(b"%PDF-1.4 fake")
            try:
                self.assertEqual(stream.document.content, "Intro")
                self.assertEqual(stream.image_count, 0)
                self.assertEqual(list(stream.images), [])
                # Zero surviving images -> temp dir cleaned up immediately.
                self.assertFalse(os.path.exists(created_dirs[-1]))
            finally:
                stream.close()

        # Cut right inside `<img alt="t" src="images/fig2.png"/>` after fig1 completes.
        cut_in_html = dataclasses.replace(CONFIG, odl_max_content_chars=55)
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", cut_in_html):
            stream = OpenDataLoaderParser(
                file_name="htmlcut.pdf", file_type="pdf"
            ).parse_stream(b"%PDF-1.4 fake")
            try:
                self.assertIn("![图1 (系统架构)](images/fig1.png)", stream.document.content)
                self.assertNotIn("<img", stream.document.content)
                self.assertEqual(stream.image_count, 1)
                items = list(stream.images)
                self.assertEqual([it.ref_path for it in items], ["images/fig1.png"])
            finally:
                stream.close()
            self.assertFalse(os.path.exists(created_dirs[-1]))

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_truncation_cuts_cleanly_and_prunes_orphaned_images(
        self, mock_convert, mock_avail
    ):
        mock_avail.return_value = (True, "")
        fig1 = _png_bytes(160, 120, (10, 20, 30))
        fig2 = _png_bytes(160, 120, (40, 50, 60))

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "fig1.png"), "wb") as f:
                f.write(fig1)
            with open(os.path.join(image_dir, "fig2.png"), "wb") as f:
                f.write(fig2)
            with open(md_path, "w", encoding="utf-8") as f:
                f.write(
                    "# Title\n\n"
                    "![kept](images/fig1.png)\n\n"
                    + ("body text line.\n" * 20)
                    + "![pruned](images/fig2.png)\n"
                )

        mock_convert.side_effect = fake_convert
        capped = dataclasses.replace(CONFIG, odl_max_content_chars=80)
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", capped):
            parser = OpenDataLoaderParser(file_name="doc.pdf", file_type="pdf")
            doc = parser.parse_into_text(b"%PDF-1.4 fake")

        self.assertLessEqual(len(doc.content), 80)
        self.assertEqual(list(doc.images.keys()), ["images/fig1.png"])
        self.assertNotIn("images/fig2.png", doc.content)
        self.assertNotIn("images/fig2.png", doc.images)

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_truncation_avoids_mid_image_tag_on_single_line(
        self, mock_convert, mock_avail
    ):
        mock_avail.return_value = (True, "")

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "fig1.png"), "wb") as f:
                f.write(_png_bytes(160, 120))
            with open(md_path, "w", encoding="utf-8") as f:
                f.write("Hello world intro text ![caption](images/fig1.png) trailing")

        mock_convert.side_effect = fake_convert
        # Limit falls right inside `![caption](images/fig1.png)`
        capped = dataclasses.replace(CONFIG, odl_max_content_chars=38)
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", capped):
            parser = OpenDataLoaderParser(file_name="doc.pdf", file_type="pdf")
            doc = parser.parse_into_text(b"%PDF-1.4 fake")

        self.assertEqual(doc.content, "Hello world intro text")
        self.assertEqual(doc.images, {})

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_watermark_eviction_backfills_earlier_deferred_figures_in_order(
        self, mock_convert, mock_avail
    ):
        """When an early watermark fills count/byte caps and is later evicted,
        earlier real figures that were deferred due to the cap must be recovered
        in document order ahead of later figures."""
        mock_avail.return_value = (True, "")
        wm = _png_bytes(160, 80, (190, 190, 190))
        fig_early = _png_bytes(200, 150, (20, 80, 210))
        fig_late = _png_bytes(220, 160, (210, 80, 20))

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "wm_0.png"), "wb") as f:
                f.write(wm)
            with open(os.path.join(image_dir, "fig_early.png"), "wb") as f:
                f.write(fig_early)
            for i in range(1, 10):
                with open(os.path.join(image_dir, f"wm_{i}.png"), "wb") as f:
                    f.write(wm)
            with open(os.path.join(image_dir, "fig_late.png"), "wb") as f:
                f.write(fig_late)
            lines = [
                "# Backfill Order\n\n",
                "![w0](images/wm_0.png)\n\n",
                "![early](images/fig_early.png)\n\n",
            ]
            lines.extend(f"![w{i}](images/wm_{i}.png)\n\n" for i in range(1, 10))
            lines.append("![late](images/fig_late.png)\n")
            with open(md_path, "w", encoding="utf-8") as f:
                f.write("".join(lines))

        mock_convert.side_effect = fake_convert
        capped = dataclasses.replace(
            CONFIG,
            odl_max_images=1,
            odl_repeat_image_threshold=10,
        )
        with mock.patch("docreader.parser.opendataloader_parser.CONFIG", capped):
            doc = OpenDataLoaderParser(file_name="order.pdf", file_type="pdf").parse_into_text(
                b"%PDF-1.4 fake"
            )

        self.assertEqual(list(doc.images.keys()), ["images/fig_early.png"])
        self.assertIn("![early](images/fig_early.png)", doc.content)
        self.assertNotIn("fig_late.png", doc.content)
        self.assertNotIn("wm_", doc.content)

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_parse_stream_stages_kept_files_and_deletes_work_dir_immediately(
        self, mock_convert, mock_avail
    ):
        mock_avail.return_value = (True, "")
        fig = _png_bytes(160, 120, (90, 40, 180))
        tiny = _png_bytes(20, 20, (10, 10, 10))
        work_dirs = []
        stream_dirs = []
        real_tmpdir = tempfile.TemporaryDirectory

        def track_tmpdir(*args, **kwargs):
            td = real_tmpdir(*args, **kwargs)
            if kwargs.get("prefix") == "weknora-odl-stream-":
                stream_dirs.append(td.name)
            return td

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            work_dirs.append(output_dir)
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "fig.png"), "wb") as f:
                f.write(fig)
            with open(os.path.join(image_dir, "discarded_tiny.png"), "wb") as f:
                f.write(tiny)
            with open(os.path.join(image_dir, "unreferenced.png"), "wb") as f:
                f.write(fig)
            with open(md_path, "w", encoding="utf-8") as f:
                f.write(
                    "# Streamed Doc\n\nParagraph text.\n\n"
                    "![tiny](images/discarded_tiny.png)\n\n"
                    "![fig](images/fig.png)\n"
                )

        mock_convert.side_effect = fake_convert

        with mock.patch(
            "docreader.parser.opendataloader_parser.tempfile.TemporaryDirectory",
            side_effect=track_tmpdir,
        ):
            parser = OpenDataLoaderParser(file_name="stream.pdf", file_type="pdf")
            stream = parser.parse_stream(b"%PDF-1.4 fake")
        try:
            self.assertEqual(stream.image_count, 1)
            self.assertEqual(stream.document.images, {})
            # Raw work_dir (with discarded/unreferenced files) is already gone!
            self.assertFalse(os.path.exists(work_dirs[0]))
            # Only the kept file sits in the compact stream staging directory.
            self.assertEqual(len(stream_dirs), 1)
            self.assertTrue(os.path.isdir(stream_dirs[0]))
            self.assertEqual(len(os.listdir(stream_dirs[0])), 1)
            items = list(stream.images)
            self.assertEqual(len(items), 1)
            self.assertEqual(items[0].ref_path, "images/fig.png")
            self.assertEqual(items[0].image_data, fig)
        finally:
            stream.close()
        self.assertFalse(os.path.exists(stream_dirs[0]))

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_parse_stream_early_close_cleans_up_staged_dir(
        self, mock_convert, mock_avail
    ):
        mock_avail.return_value = (True, "")
        work_dirs = []
        stream_dirs = []
        real_tmpdir = tempfile.TemporaryDirectory

        def track_tmpdir(*args, **kwargs):
            td = real_tmpdir(*args, **kwargs)
            if kwargs.get("prefix") == "weknora-odl-stream-":
                stream_dirs.append(td.name)
            return td

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            work_dirs.append(output_dir)
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "fig.png"), "wb") as f:
                f.write(_png_bytes(160, 120))
            with open(md_path, "w", encoding="utf-8") as f:
                f.write("# Streamed Doc\n\nParagraph text.\n\n![fig](images/fig.png)\n")

        mock_convert.side_effect = fake_convert

        with mock.patch(
            "docreader.parser.opendataloader_parser.tempfile.TemporaryDirectory",
            side_effect=track_tmpdir,
        ):
            parser = OpenDataLoaderParser(file_name="abort.pdf", file_type="pdf")
            stream = parser.parse_stream(b"%PDF-1.4 fake")
        self.assertFalse(os.path.exists(work_dirs[0]))
        self.assertTrue(os.path.isdir(stream_dirs[0]))
        # Close without consuming images (simulates client cancellation).
        stream.close()
        self.assertFalse(os.path.exists(stream_dirs[0]))

    @mock.patch("docreader.parser.opendataloader_parser.opendataloader_available")
    @mock.patch("docreader.parser.opendataloader_parser._run_convert")
    def test_parse_accepts_file_name_over_255_bytes(self, mock_convert, mock_avail):
        mock_avail.return_value = (True, "")

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            with open(os.path.join(output_dir, f"{stem}.md"), "w") as f:
                f.write("# Long title\n\nBody text long enough to skip the scan fallback.\n")

        mock_convert.side_effect = fake_convert

        # 284 characters / 844 bytes: over the 255 limit whether the filesystem
        # counts bytes (ext4) or characters (APFS).
        long_name = "保险条款" * 70 + ".pdf"
        self.assertGreater(len(long_name), 255)
        parser = OpenDataLoaderParser(file_name=long_name, file_type="pdf")
        doc = parser.parse_into_text(b"%PDF-1.4 fake")
        self.assertIn("# Long title", doc.content)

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
