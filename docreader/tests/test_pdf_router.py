import io
import os
import unittest
from contextlib import contextmanager
from dataclasses import replace
from types import SimpleNamespace
from unittest.mock import patch

from PIL import Image

import docreader.parser.pdf_parser as pdf_parser
from docreader.parser.pdf_parser import (
    PDFParser,
    _classify_page,
    _encode_rendered_page_images,
    _filter_reading_columns,
    _group_lines,
    _is_artifact_column,
    _chars_to_layout_markdown,
    _join_line_glyphs,
    _looks_like_numeric_table_columns,
    _merge_orphan_punctuation_lines,
    _page_chars,
    _point_in_boxes,
    _postprocess_pdf_text,
    _segments_to_markdown,
    _select_embedded_images,
    _should_prefer_plain,
    _split_columns,
    _strip_repeating_lines,
    _tail_looks_like_numeric_table,
)


def _char(ch, x0, x1, y0, y1):
    return {"x0": x0, "x1": x1, "y0": y0, "y1": y1, "ch": ch}


def _advance_char(ch, x0, x1, ax0, ax1, y0=0, y1=10):
    """A glyph carrying both its ink box (x0/x1) and its advance box (ax0/ax1)."""
    return {"x0": x0, "x1": x1, "ax0": ax0, "ax1": ax1, "y0": y0, "y1": y1, "ch": ch}


def _line(text, h):
    return {"text": text, "h": h}


def _make_image_only_pdf(num_pages: int = 2) -> bytes:
    buf = io.BytesIO()
    pages = [Image.new("RGB", (64, 64), color) for color in ("white", "black")]
    pages = (pages * ((num_pages // 2) + 1))[:num_pages]
    pages[0].save(buf, format="PDF", save_all=True, append_images=pages[1:])
    return buf.getvalue()


class ClassifyPageTest(unittest.TestCase):
    def test_full_page_image_is_scanned_even_with_text(self):
        # Scanned newspaper: image covers the page, embedded OCR text exists.
        self.assertEqual(_classify_page(2.0, 1620), "scanned")
        # Scanned UN doc with garbled OCR text layer (ratio ~1.0).
        self.assertEqual(_classify_page(1.0, 1500), "scanned")

    def test_native_text_page_is_text(self):
        self.assertEqual(_classify_page(0.01, 673), "text")
        self.assertEqual(_classify_page(0.0, 1200), "text")

    def test_sparse_text_with_image_is_scanned(self):
        self.assertEqual(_classify_page(0.3, 2), "scanned")

    def test_blank_page_is_text(self):
        # No image, no text -> not rendered as an image.
        self.assertEqual(_classify_page(0.0, 0), "text")


class RenderedPageEncodingTest(unittest.TestCase):
    def test_encoding_releases_raw_pages_as_it_builds_response_images(self):
        rendered = {1: b"page-two", 0: b"page-one"}

        encoded = _encode_rendered_page_images(rendered, "scan")

        self.assertEqual(rendered, {})
        self.assertEqual(
            encoded,
            {
                "images/scan_page_1.jpg": "cGFnZS1vbmU=",
                "images/scan_page_2.jpg": "cGFnZS10d28=",
            },
        )


class PDFStreamTest(unittest.TestCase):
    def test_router_streams_scanned_pages_without_materializing_images(self):
        content = _make_image_only_pdf(2)
        real_render = pdf_parser._render_page_to_jpeg

        with patch.object(
            pdf_parser,
            "CONFIG",
            replace(pdf_parser.CONFIG, pdf_render_parallelism=1),
        ):
            with patch.object(
                pdf_parser,
                "_render_page_to_jpeg",
                wraps=real_render,
            ) as render:
                stream = PDFParser(file_name="scan.pdf").parse_stream(content)
                try:
                    self.assertEqual(stream.image_count, 2)
                    self.assertEqual(stream.document.images, {})
                    self.assertEqual(
                        stream.document.metadata["scanned_page_count"], 2
                    )
                    self.assertEqual(render.call_count, 0)

                    image = next(stream.images)
                    self.assertEqual(image.ref_path, "images/scan_page_1.jpg")
                    self.assertEqual(render.call_count, 1)
                finally:
                    stream.close()

    def test_scanned_pages_are_rendered_lazily_in_bounded_batches(self):
        content = _make_image_only_pdf(40)
        real_render = pdf_parser._render_page_to_jpeg

        with patch.object(
            pdf_parser,
            "CONFIG",
            replace(pdf_parser.CONFIG, pdf_render_parallelism=1),
        ):
            with patch.object(
                pdf_parser,
                "_render_page_to_jpeg",
                wraps=real_render,
            ) as render:
                stream = PDFParser(
                    file_name="scan.pdf", pdf_force_scanned=True
                ).parse_stream(content)
                try:
                    self.assertEqual(stream.image_count, 40)
                    self.assertEqual(stream.document.images, {})
                    self.assertEqual(render.call_count, 0)

                    first = next(stream.images)
                    self.assertEqual(first.ref_path, "images/scan_page_1.jpg")
                    self.assertTrue(first.image_data.startswith(b"\xff\xd8"))
                    self.assertEqual(render.call_count, 1)

                    for _ in range(pdf_parser.PDF_STREAM_RENDER_BATCH_PAGES - 1):
                        next(stream.images)
                    self.assertEqual(
                        render.call_count, pdf_parser.PDF_STREAM_RENDER_BATCH_PAGES
                    )

                    next_batch = next(stream.images)
                    expected_next_page = (
                        pdf_parser.PDF_STREAM_RENDER_BATCH_PAGES + 1
                    )
                    self.assertEqual(
                        next_batch.ref_path,
                        f"images/scan_page_{expected_next_page}.jpg",
                    )
                    self.assertEqual(
                        render.call_count,
                        pdf_parser.PDF_STREAM_RENDER_BATCH_PAGES + 1,
                    )
                finally:
                    stream.close()

    def test_parallel_stream_bounds_in_flight_render_results(self):
        tracker = {
            "submitted": 0,
            "pending": 0,
            "max_pending": 0,
            "shutdown": False,
        }
        events = []

        @contextmanager
        def tracking_limit(*args, **kwargs):
            events.append("limit-enter")
            try:
                yield
            finally:
                events.append("limit-exit")

        class Future:
            def __init__(self, value):
                self.value = value
                self.pending = True

            def result(self):
                if self.pending:
                    self.pending = False
                    tracker["pending"] -= 1
                return self.value

            def cancel(self):
                if self.pending:
                    self.pending = False
                    tracker["pending"] -= 1
                return True

        class Executor:
            def __init__(self, **kwargs):
                pass

            def submit(self, _fn, args):
                index = args[0]
                tracker["submitted"] += 1
                tracker["pending"] += 1
                tracker["max_pending"] = max(
                    tracker["max_pending"], tracker["pending"]
                )
                return Future((index, b"jpeg"))

            def shutdown(self, **kwargs):
                tracker["shutdown"] = True
                events.append("shutdown")

        with patch.object(pdf_parser, "_select_mp_context", return_value=object()):
            with patch("concurrent.futures.ProcessPoolExecutor", Executor):
                with patch.object(
                    pdf_parser, "parser_worker_limit", tracking_limit
                ):
                    images = pdf_parser._iter_scanned_pages_from_path(
                        "unused.pdf",
                        list(range(100)),
                        "scan",
                        1.0,
                        85,
                        0,
                        4,
                    )
                    try:
                        first = next(images)
                        self.assertEqual(first.ref_path, "images/scan_page_1.jpg")
                        self.assertEqual(tracker["submitted"], 9)
                        self.assertEqual(tracker["pending"], 8)
                        self.assertEqual(tracker["max_pending"], 8)

                        second = next(images)
                        self.assertEqual(second.ref_path, "images/scan_page_2.jpg")
                        self.assertLessEqual(tracker["pending"], 8)
                    finally:
                        images.close()

        self.assertEqual(tracker["pending"], 0)
        self.assertTrue(tracker["shutdown"])
        self.assertLess(events.index("shutdown"), events.index("limit-exit"))

    def test_unconsumed_stream_removes_temporary_pdf(self):
        content = _make_image_only_pdf(2)
        real_write = pdf_parser._write_pdf_temp_file
        created_paths = []

        def record_temp_path(pdf_bytes):
            path = real_write(pdf_bytes)
            created_paths.append(path)
            return path

        with patch.object(
            pdf_parser,
            "CONFIG",
            replace(pdf_parser.CONFIG, pdf_render_parallelism=1),
        ):
            with patch.object(
                pdf_parser,
                "_write_pdf_temp_file",
                side_effect=record_temp_path,
            ):
                stream = PDFParser(
                    file_name="scan.pdf", pdf_force_scanned=True
                ).parse_stream(content)
                temp_path = created_paths[0]
                try:
                    self.assertTrue(os.path.exists(temp_path))
                finally:
                    stream.close()
                self.assertFalse(os.path.exists(temp_path))

    def test_unary_pdf_parser_still_collects_scanned_images(self):
        content = _make_image_only_pdf(2)
        with patch.object(
            pdf_parser,
            "CONFIG",
            replace(pdf_parser.CONFIG, pdf_render_parallelism=1),
        ):
            document = PDFParser(
                file_name="scan.pdf", pdf_force_scanned=True
            ).parse_into_text(content)

        self.assertEqual(len(document.images), 2)
        self.assertIn("images/scan_page_1.jpg", document.images)
        self.assertIn("images/scan_page_2.jpg", document.images)


class StripRepeatingLinesTest(unittest.TestCase):
    def test_removes_repeated_header_footer(self):
        header = "ACME CONFIDENTIAL"
        texts = [f"{header}\nbody page {i}\npage {i} footer" for i in range(6)]
        # Make the footer identical across pages so it is detected.
        texts = [f"{header}\nbody page {i}\nshared footer" for i in range(6)]
        classes = ["text"] * 6
        cleaned = _strip_repeating_lines(texts, classes)
        for page in cleaned:
            self.assertNotIn(header, page)
            self.assertNotIn("shared footer", page)
        self.assertIn("body page 0", cleaned[0])

    def test_keeps_lines_when_too_few_pages(self):
        texts = ["HEADER\nbody"] * 2
        classes = ["text"] * 2
        self.assertEqual(_strip_repeating_lines(texts, classes), texts)


class SelectEmbeddedImagesTest(unittest.TestCase):
    def _fig(self, page, h="fig", w=200, ht=200, area=0.2):
        return {"page": page, "width": w, "height": ht, "area_ratio": area, "hash": h}

    def test_keeps_real_figure(self):
        meta = [self._fig(0, "a")]
        self.assertEqual(_select_embedded_images(meta, 1), [0])

    def test_drops_tiny_and_small_images(self):
        meta = [
            self._fig(0, "tiny_area", area=0.001),  # too small a share
            self._fig(0, "tiny_px", w=20, ht=20),  # too few pixels
        ]
        self.assertEqual(_select_embedded_images(meta, 1), [])

    def test_drops_repeated_logo_watermark(self):
        # Same hash on 5 of 6 text pages -> running logo/watermark.
        meta = [self._fig(p, "logo") for p in range(5)]
        meta.append(self._fig(5, "unique"))
        kept = _select_embedded_images(meta, 6)
        kept_hashes = {meta[i]["hash"] for i in kept}
        self.assertNotIn("logo", kept_hashes)
        self.assertIn("unique", kept_hashes)

    def test_dedups_identical_image_on_same_page(self):
        meta = [self._fig(0, "dup"), self._fig(0, "dup")]
        self.assertEqual(len(_select_embedded_images(meta, 1)), 1)

    def test_respects_max_images_cap(self):
        meta = [self._fig(i, f"h{i}") for i in range(10)]
        self.assertEqual(len(_select_embedded_images(meta, 10, max_images=3)), 3)


class ReadingOrderTest(unittest.TestCase):
    def test_single_column_stays_single(self):
        # One column of glyphs at x~100, no full-height gutter.
        chars = [_char("a", 100, 110, 700 - i * 12, 712 - i * 12) for i in range(5)]
        cols = _split_columns(chars, scale=12.0, width=600.0)
        self.assertEqual(len(cols), 1)

    def test_two_columns_split_left_to_right(self):
        # Left column x~50-150, right column x~400-500, wide empty gutter between.
        left = [_char("L", 50, 150, 700 - i * 12, 712 - i * 12) for i in range(4)]
        right = [_char("R", 400, 500, 700 - i * 12, 712 - i * 12) for i in range(4)]
        cols = _split_columns(left + right, scale=12.0, width=600.0)
        self.assertEqual(len(cols), 2)
        # Reading order: left column before right column.
        self.assertEqual(cols[0][0]["ch"], "L")
        self.assertEqual(cols[1][0]["ch"], "R")

    def test_group_lines_orders_by_y_then_x(self):
        # Two visual lines; within a line glyphs given out of x-order.
        chars = [
            _char("B", 110, 120, 700, 712),  # adjacent to A (no word-sized gap)
            _char("A", 100, 110, 700, 712),
            _char("C", 100, 110, 680, 692),  # next line down
        ]
        lines = _group_lines(chars)
        self.assertEqual([ln["text"] for ln in lines], ["AB", "C"])

    def test_join_line_glyphs_inserts_word_spaces(self):
        # Wide gap between "copy" and "of" mimics positioned OCR / text layers.
        chars = [
            _char("c", 0, 4, 0, 10),
            _char("f", 10, 14, 0, 10),
        ]
        self.assertEqual(_join_line_glyphs(chars), "c f")

    def test_join_line_glyphs_keeps_adjacent_letters(self):
        chars = [_char("A", 100, 110, 700, 712), _char("B", 110, 120, 700, 712)]
        self.assertEqual(_join_line_glyphs(chars), "AB")

    def test_join_line_glyphs_keeps_kerning_gaps_inside_numbers(self):
        # Right-aligned PDF table cells often add a small gap between digit
        # glyphs.  It is not a word boundary.
        chars = [
            _char("1", 0, 4, 0, 10),
            _char("2", 7, 11, 0, 10),
            _char("4", 14, 18, 0, 10),
        ]
        self.assertEqual(_join_line_glyphs(chars), "124")

    def test_join_line_glyphs_measures_gaps_on_the_advance_box(self):
        # "report ID": I's ink box is 1.16 wide but its advance is 3.34, so an
        # ink-box measurement sees a 2.05 gap before D.  That beats the line's
        # ink threshold (1.66) and splits the token into "I D".  On the advance
        # box the two glyphs abut exactly, so the token stays intact.
        chars = [
            _advance_char("I", 1.10, 2.26, 0.00, 3.34),
            _advance_char("D", 4.31, 11.43, 3.34, 12.00),
        ]
        self.assertEqual(_join_line_glyphs(chars), "ID")

    def test_join_line_glyphs_without_an_advance_box_uses_ink(self):
        # Callers that build glyphs by hand keep the ink-box behaviour.
        chars = [
            _char("I", 1.10, 2.26, 0, 10),
            _char("D", 4.31, 11.43, 0, 10),
        ]
        self.assertEqual(_join_line_glyphs(chars), "I D")

    def test_join_line_glyphs_keeps_large_numeric_cell_gap(self):
        chars = [
            _char("1", 0, 4, 0, 10),
            _char("2", 20, 24, 0, 10),
        ]
        self.assertEqual(_join_line_glyphs(chars), "1 2")


class HeadingDetectionTest(unittest.TestCase):
    def test_promotes_large_line_to_heading(self):
        lines = [_line("Big Title", 24.0)] + [_line(f"body {i}", 10.0) for i in range(6)]
        md = _segments_to_markdown(lines)
        self.assertTrue(md.startswith("# Big Title"))
        self.assertIn("\nbody 0", md)

    def test_does_not_promote_when_sizes_uniform(self):
        lines = [_line(f"line {i}", 10.0) for i in range(6)]
        md = _segments_to_markdown(lines)
        self.assertNotIn("#", md)

    def test_skips_sentence_like_long_lines(self):
        # Large but ends with a period and is long -> body text, not a heading.
        lines = [_line("x" * 90 + ".", 30.0)] + [_line("y", 10.0) for _ in range(6)]
        md = _segments_to_markdown(lines)
        self.assertFalse(md.startswith("#"))


class HiddenTextFilterTest(unittest.TestCase):
    def test_point_in_boxes(self):
        boxes = [(0.0, 0.0, 10.0, 10.0)]
        self.assertTrue(_point_in_boxes(5.0, 5.0, boxes))
        self.assertFalse(_point_in_boxes(20.0, 5.0, boxes))

    def test_unreadable_box_does_not_claim_hidden_text_was_filtered(self):
        from types import SimpleNamespace

        def charbox(index, **kwargs):
            if index == 0:
                raise ValueError("unreadable glyph box")
            return 10.0, 10.0, 20.0, 20.0

        textpage = SimpleNamespace(
            count_chars=lambda: 2,
            get_charbox=charbox,
            get_text_range=lambda index, length: "a",
        )
        page = SimpleNamespace(get_size=lambda: (100.0, 100.0), get_objects=lambda: [])
        raw = SimpleNamespace(FPDF_PAGEOBJ_TEXT=1)
        chars, _, filtered = _page_chars(textpage, page, raw, return_filter_info=True)
        self.assertEqual(len(chars), 1)
        self.assertFalse(filtered)
        textpage.count_chars = lambda: 0
        self.assertEqual(_page_chars(textpage, page, raw, return_filter_info=True), ([], 0.0, False))

    def test_page_chars_reports_filtered_off_page_glyphs(self):
        class FakeTextPage:
            chars = [
                ("visible", (10.0, 10.0, 20.0, 20.0)),
                ("hidden", (-20.0, 10.0, -10.0, 20.0)),
            ]

            def count_chars(self):
                return len(self.chars)

            def get_charbox(self, index):
                return self.chars[index][1]

            def get_text_range(self, index, length=1):
                return self.chars[index][0][0]

        class FakePage:
            def get_size(self):
                return 100.0, 100.0

            def get_objects(self):
                return []

        class FakeRaw:
            FPDF_PAGEOBJ_TEXT = 1

        chars, width, filtered = _page_chars(
            FakeTextPage(), FakePage(), FakeRaw(), return_filter_info=True
        )
        self.assertEqual(width, 100.0)
        self.assertEqual(len(chars), 1)
        self.assertTrue(filtered)


class _FakeTextPage:
    """Textpage double built from ``(ch, tight_box, loose_box)`` triples.

    Boxes are pdfium-style ``(left, bottom, right, top)``; ``loose=True``
    returns the second box so a test controls the advance box independently.
    """

    def __init__(self, glyphs):
        self.glyphs = glyphs

    def count_chars(self):
        return len(self.glyphs)

    def get_charbox(self, index, **kwargs):
        tight, loose = self.glyphs[index][1], self.glyphs[index][2]
        return loose if kwargs.get("loose") else tight

    def get_text_range(self, index, length=1):
        return self.glyphs[index][0]


def _fake_page(width=600.0, height=800.0):
    return SimpleNamespace(get_size=lambda: (width, height), get_objects=lambda: [])


def _fake_raw():
    return SimpleNamespace(FPDF_PAGEOBJ_TEXT=1)


def _glyph(ch, ax0, ax1, y0, y1, ink=None):
    """A glyph with advance box ``[ax0, ax1]`` and ink box ``ink``."""
    if ink is None:
        ink = (ax0, y0, ax1, y1)
    return (ch, ink, (ax0, y0, ax1, y1))


def _point_glyph(ch, x, y):
    """A glyph pdfium reports as a single point (degenerate tight and loose box)."""
    return (ch, (x, y, x, y), (x, y, x, y))


class DegenerateSpaceGlyphTest(unittest.TestCase):
    """Real U+0020 glyphs reported as a single point must survive layout.

    Some Chrome-on-macOS exports (e.g. Arial-BoldMT subsets) give space
    glyphs a zero-size box on the baseline. Before the repair in _page_chars
    such a space split off into a line of its own in _group_lines (its center
    y sits far below the line) and was dropped after strip, and the
    advance-box word-gap inference cannot recover it either: a CJK-heavy line
    raises the median glyph width, so the one-space advance gap stays below
    the 0.4 x median threshold.
    """

    def _mixed_heading_page(self):
        # "测试样本 B 第 1 页": 26pt CJK advances with one-space (7.22pt)
        # gaps, so the inter-word gap stays below the 10.4pt threshold and
        # only the real space glyphs can restore the separators.
        return _FakeTextPage(
            [
                _glyph("测", 50.00, 76.00, 700.0, 726.0, ink=(51.0, 702.0, 75.0, 724.0)),
                _glyph("试", 76.00, 102.00, 700.0, 726.0, ink=(77.0, 702.0, 101.0, 724.0)),
                _glyph("样", 102.00, 128.00, 700.0, 726.0, ink=(103.0, 702.0, 127.0, 724.0)),
                _glyph("本", 128.00, 154.00, 700.0, 726.0, ink=(129.0, 702.0, 153.0, 724.0)),
                _point_glyph(" ", 158.00, 690.0),
                _glyph("B", 161.22, 179.22, 700.0, 726.0, ink=(162.5, 703.0, 178.0, 724.0)),
                _point_glyph(" ", 165.00, 690.0),
                _glyph("第", 186.44, 212.44, 700.0, 726.0, ink=(187.5, 702.0, 211.5, 724.0)),
                _point_glyph(" ", 190.00, 690.0),
                _glyph("1", 219.66, 233.66, 700.0, 726.0, ink=(221.5, 703.0, 232.0, 724.0)),
                _point_glyph(" ", 222.00, 690.0),
                _glyph("页", 240.88, 266.88, 700.0, 726.0, ink=(241.9, 702.0, 265.9, 724.0)),
            ]
        )

    def test_zero_box_space_keeps_its_place_in_a_mixed_line(self):
        chars, width = _page_chars(
            self._mixed_heading_page(), _fake_page(), _fake_raw()
        )
        spaces = [c for c in chars if c["ch"] == " "]
        self.assertEqual(len(spaces), 4)
        for space in spaces:
            # Pinned to the previous glyph's advance end, with its vertical
            # extent, so _group_lines keeps the space inside its line.
            self.assertEqual(space["x0"], space["x1"])
            self.assertEqual(space["ax0"], space["ax1"])
            self.assertAlmostEqual(space["y1"] - space["y0"], 26.0)
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertIn("测试样本 B 第 1 页", md)
        self.assertNotIn("测试样本B第1页", md)

    def test_pinned_space_does_not_sort_past_the_next_glyph(self):
        # pdfium reports the degenerate space far right of its true position;
        # pinning to the previous advance end keeps the glyph order intact.
        glyphs = [
            _glyph("A", 100.00, 120.00, 700.0, 726.0, ink=(101.0, 702.0, 119.0, 724.0)),
            _point_glyph(" ", 200.00, 690.0),
            _glyph("B", 127.22, 145.22, 700.0, 726.0, ink=(128.0, 702.0, 144.0, 724.0)),
        ]
        chars, width = _page_chars(_FakeTextPage(glyphs), _fake_page(), _fake_raw())
        self.assertEqual((chars[1]["x0"], chars[1]["x1"]), (120.0, 120.0))
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertIn("A B", md)
        self.assertNotIn("AB", md)

    def test_first_glyph_after_a_line_break_does_not_attach_upward(self):
        glyphs = [
            _glyph("A", 50.0, 70.0, 700.0, 726.0),
            _glyph("B", 70.0, 90.0, 700.0, 726.0),
            _glyph("C", 90.0, 110.0, 700.0, 726.0),
            ("\n", (0.0, 0.0, 0.0, 0.0), (0.0, 0.0, 0.0, 0.0)),
            _point_glyph(" ", 198.0, 600.0),
            _glyph("D", 200.0, 220.0, 600.0, 626.0),
            _glyph("E", 220.0, 240.0, 600.0, 626.0),
            _glyph("F", 240.0, 260.0, 600.0, 626.0),
        ]
        chars, width = _page_chars(_FakeTextPage(glyphs), _fake_page(), _fake_raw())
        space = [c for c in chars if c["ch"] == " "][0]
        # Still the raw point pdfium reported: a leading space has no previous
        # glyph on its own line to borrow geometry from.
        self.assertEqual((space["x0"], space["x1"]), (198.0, 198.0))
        self.assertEqual((space["y0"], space["y1"]), (600.0, 600.0))
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertEqual(md.splitlines(), ["ABC", "DEF"])

    def test_normal_box_spaces_are_untouched(self):
        # Exporters with ordinary space boxes (Pages, Helvetica) must produce
        # byte-identical output with the repair in place.
        glyphs = [
            _glyph("H", 50.0, 64.4, 700.0, 726.0, ink=(51.0, 702.0, 63.4, 724.0)),
            _glyph("e", 64.4, 75.1, 700.0, 726.0, ink=(65.4, 702.0, 74.1, 724.0)),
            _glyph("l", 75.1, 80.6, 700.0, 726.0, ink=(76.1, 702.0, 79.6, 724.0)),
            _glyph("l", 80.6, 86.1, 700.0, 726.0, ink=(81.6, 702.0, 85.1, 724.0)),
            _glyph("o", 86.1, 97.0, 700.0, 726.0, ink=(87.1, 702.0, 96.0, 724.0)),
            _glyph(" ", 97.0, 104.8, 700.0, 726.0, ink=(99.0, 710.0, 102.0, 720.0)),
            _glyph("W", 104.8, 122.6, 700.0, 726.0, ink=(105.8, 702.0, 121.6, 724.0)),
            _glyph("o", 122.6, 133.5, 700.0, 726.0, ink=(123.6, 702.0, 132.5, 724.0)),
            _glyph("r", 133.5, 140.1, 700.0, 726.0, ink=(134.5, 702.0, 139.1, 724.0)),
            _glyph("l", 140.1, 145.6, 700.0, 726.0, ink=(141.1, 702.0, 144.6, 724.0)),
            _glyph("d", 145.6, 156.4, 700.0, 726.0, ink=(146.6, 702.0, 155.4, 724.0)),
        ]
        chars, width = _page_chars(_FakeTextPage(glyphs), _fake_page(), _fake_raw())
        space = [c for c in chars if c["ch"] == " "][0]
        # x keeps its tight box; y keeps the loose box's vertical extent, the
        # same mix every non-degenerate glyph gets.
        self.assertEqual(
            (space["x0"], space["y0"], space["x1"], space["y1"]),
            (99.0, 700.0, 102.0, 726.0),
        )
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertIn("Hello World", md)


class MarginColumnFilterTest(unittest.TestCase):
    @staticmethod
    def _table_chars(rows):
        chars = []
        for i, (label, value) in enumerate(rows):
            y = 700 - i * 40
            for j, ch in enumerate(label):
                chars.append(_char(ch, 50 + j * 8, 56 + j * 8, y, y + 10))
            if value is not None:
                for j, ch in enumerate(value):
                    chars.append(_char(ch, 500 + j * 8, 506 + j * 8, y, y + 10))
        for j, ch in enumerate("ITEM"):
            chars.append(_char(ch, 50 + j * 8, 56 + j * 8, 740, 750))
        for j, ch in enumerate("QUANTITY"):
            chars.append(_char(ch, 500 + j * 8, 506 + j * 8, 740, 750))
        return chars

    def test_drops_narrow_vertical_margin_column(self):
        # Mimics arXiv sidebar: narrow x span, one glyph per line.
        margin = [
            _char(c, 20, 28, 500 - i * 14, 512 - i * 14)
            for i, c in enumerate("0202luJ22")
        ]
        body = [
            _char("L", 160, 170, 700, 712),
            _char("a", 170, 180, 700, 712),
            _char("n", 180, 190, 700, 712),
        ]
        cols = _filter_reading_columns(margin + body, scale=10.0, width=612.0)
        self.assertEqual(len(cols), 1)
        self.assertEqual(cols[0][0]["ch"], "L")

    def test_keeps_real_two_column_layout(self):
        left = [_char("L", 50, 150, 700 - i * 12, 712 - i * 12) for i in range(4)]
        right = [_char("R", 400, 500, 700 - i * 12, 712 - i * 12) for i in range(4)]
        cols = _filter_reading_columns(left + right, scale=12.0, width=600.0)
        self.assertEqual(len(cols), 2)

    def test_numeric_table_hint_requires_aligned_value_column(self):
        # A narrow quantity column aligned with labels is a table, not a
        # margin watermark.  The hint is consumed before artifact filtering.
        chars = []
        for i, label in enumerate(("ITEM", "Aster", "Willow")):
            y = 700 - i * 40
            for j, ch in enumerate(label):
                chars.append(_char(ch, 50 + j * 8, 56 + j * 8, y, y + 10))
        for i, value in enumerate(("QUANTITY", "124", "237")):
            y = 700 - i * 40
            for j, ch in enumerate(value):
                chars.append(_char(ch, 500 + j * 8, 506 + j * 8, y, y + 10))
        self.assertTrue(
            _looks_like_numeric_table_columns(chars, scale=10.0, width=600.0)
        )

    def test_numeric_table_keeps_rows_and_drops_unrelated_artifact_column(self):
        chars = self._table_chars([("Aster", "124"), ("Willow", "237")])
        chars.extend(
            _char(c, 20, 28, 500 - i * 14, 512 - i * 14)
            for i, c in enumerate("0202luJ22")
        )
        text = _chars_to_layout_markdown(chars, scale=10.0, width=600.0)
        self.assertIn("Aster 124", text)
        self.assertIn("Willow 237", text)
        self.assertNotIn("0202luJ22", text)

    def test_numeric_table_hint_does_not_match_two_text_columns(self):
        left = [_char("L", 50, 150, 700 - i * 12, 712 - i * 12) for i in range(4)]
        right = [_char("R", 400, 500, 700 - i * 12, 712 - i * 12) for i in range(4)]
        self.assertFalse(
            _looks_like_numeric_table_columns(left + right, scale=12.0, width=600.0)
        )

    def test_layout_keeps_repeated_values_and_empty_cells_in_rows(self):
        repeated = _chars_to_layout_markdown(
            self._table_chars(
                [("Aster", "1"), ("Willow", "1")]
            ),
            scale=10.0,
            width=600.0,
        )
        self.assertIn("Aster 1", repeated)
        self.assertIn("Willow 1", repeated)

        with_empty = _chars_to_layout_markdown(
            self._table_chars(
                [("Aster", None), ("Willow", "237")]
            ),
            scale=10.0,
            width=600.0,
        )
        self.assertIn("Aster", with_empty)
        self.assertIn("Willow 237", with_empty)


class PunctuationMergeTest(unittest.TestCase):
    def test_merges_orphan_periods(self):
        lines = [
            _line("Figure 1 2", 10.0),
            _line(". .", 10.0),
            _line("Next", 10.0),
        ]
        merged = _merge_orphan_punctuation_lines(lines)
        self.assertEqual([ln["text"] for ln in merged], ["Figure 1 2..", "Next"])


class PdfTextSanitizeTest(unittest.TestCase):
    def test_removes_fffe_placeholder(self):
        from docreader.parser.pdf_parser import _postprocess_pdf_text

        raw = "multi\ufffelayer and non\ufffetrivial"
        out = _postprocess_pdf_text(raw)
        self.assertEqual(out, "multilayer and nontrivial")

    def test_strips_chart_axis_run(self):
        from docreader.parser.pdf_parser import _postprocess_pdf_text

        raw = (
            "Deep convolutional neural networks have led to breakthroughs.\n"
            "0 1 2 3 4 5 6 0\n"
            "10\n"
            "20\n"
            "iter. (1e4)\n"
            "training error (%)\n"
            "56-layer\n"
            "20-layer\n"
            "Figure 1. Training error on CIFAR-10.\n"
        )
        out = _postprocess_pdf_text(raw)
        self.assertIn("breakthroughs", out)
        self.assertNotIn("56-layer", out)
        self.assertIn("Figure 1.", out)

    def test_strips_diagram_labels_above_caption(self):
        from docreader.parser.pdf_parser import _postprocess_pdf_text

        raw = (
            "Paragraph before.\n"
            "identity\n"
            "weight layer\n"
            "relu\n"
            "Figure 2. Residual learning block.\n"
            "Paragraph after.\n"
        )
        out = _postprocess_pdf_text(raw)
        self.assertIn("Paragraph before.", out)
        self.assertIn("Figure 2.", out)
        self.assertIn("Paragraph after.", out)
        self.assertNotIn("identity", out)
        self.assertNotIn("weight layer", out)

    def test_strips_arxiv_header_line(self):
        from docreader.parser.pdf_parser import _postprocess_pdf_text

        raw = "Body text.\n1\narXiv:1512.03385v1 [cs.CV] 10 Dec 2015\nMore body."
        out = _postprocess_pdf_text(raw)
        self.assertNotIn("arXiv:", out)
        self.assertIn("Body text.", out)

    def test_preserves_numeric_body_run_without_chart_context(self):
        raw = "Quantity\n124\n237\n68\n91\nEnd of inventory."
        out = _postprocess_pdf_text(raw)
        for value in ("124", "237", "68", "91"):
            self.assertIn(value, out)

    def test_preserves_numeric_body_run_with_chart_context_when_header_is_present(self):
        raw = "Quantity\n124\n237\n68\n91\ntraining error"
        out = _postprocess_pdf_text(raw)
        for value in ("124", "237", "68", "91"):
            self.assertIn(value, out)

    def test_numeric_header_and_rows_are_a_table_tail(self):
        self.assertTrue(_tail_looks_like_numeric_table(["Body", "Quantity", "124", "237"]))

    def test_table_signal_must_reach_the_current_nonempty_tail(self):
        for rows in (
            ["Aster 1", "Willow 2"],
            ["Quantity", "124", "237"],
            ["Aster", "124", "Willow", "237"],
        ):
            with self.subTest(rows=rows):
                self.assertTrue(_tail_looks_like_numeric_table(rows + [""]))
                self.assertFalse(_tail_looks_like_numeric_table(rows + ["identity"]))
                out = _postprocess_pdf_text("\n".join(rows + ["identity", "Figure 1. Diagram", "After"]))
                self.assertNotIn("identity", out)
                self.assertIn("\n".join(rows), out)

    def test_preserves_repeated_single_digit_values(self):
        from docreader.parser.pdf_parser import _postprocess_pdf_text

        raw = "ITEM QUANTITY\nAster 1\nWillow 1\nHazel 1"
        out = _postprocess_pdf_text(raw)
        self.assertIn("Aster 1", out)
        self.assertIn("Willow 1", out)
        self.assertIn("Hazel 1", out)

    def test_keeps_ambiguous_middle_page_number(self):
        from docreader.parser.pdf_parser import _postprocess_pdf_text

        out = _postprocess_pdf_text("Body\n124\nMore body\n2")
        self.assertIn("124", out)
        # An unlabelled edge number is ambiguous too, so retain it.  The
        # existing arXiv-header regression covers the explicit cleanup case.
        self.assertIn("\n2", out)

    def test_keeps_numeric_table_before_figure_caption(self):
        raw = "Header\nAster 124\nWillow 237\nFigure 1. Chart\nAfter"
        out = _postprocess_pdf_text(raw)
        self.assertIn("Aster 124", out)
        self.assertIn("Willow 237", out)
        self.assertIn("Figure 1. Chart", out)


class PlainWellFormedTest(unittest.TestCase):
    def test_academic_plain_skips_layout(self):
        from docreader.parser.pdf_parser import _plain_is_well_formed

        plain = (
            "Recent work [DL15, MBXS17] shows progress on NLP tasks "
            "with pre-trained models."
        )
        self.assertTrue(_plain_is_well_formed(plain))

    def test_glued_scan_plain_needs_layout(self):
        from docreader.parser.pdf_parser import _plain_is_well_formed

        self.assertFalse(_plain_is_well_formed("Thisisadigitalcopyofabook"))


class LayoutQualityFallbackTest(unittest.TestCase):
    def test_prefers_plain_when_many_single_char_lines(self):
        plain = "Language Models are Few-Shot Learners\nTom Brown"
        layout = "0\n2\n0\n2\nl\nu\nJ\nLan ua e Models"
        self.assertTrue(_should_prefer_plain(plain, layout))

    def test_keeps_good_layout(self):
        plain = "Hello world"
        layout = "Hello world"
        self.assertFalse(_should_prefer_plain(plain, layout))

    def test_prefers_plain_when_layout_splits_numeric_table_columns(self):
        plain = "ITEM QUANTITY\nAster 124\nWillow 237"
        layout = "ITEM\nAster\nWillow\nQUANTITY\n1 24\n237"
        self.assertTrue(_should_prefer_plain(plain, layout))

    def test_prefers_plain_when_layout_substitutes_a_numeric_value(self):
        plain = "ITEM QUANTITY\nAster 124\nWillow 237"
        layout = "ITEM QUANTITY\nAster 124\nWillow 999"
        self.assertTrue(_should_prefer_plain(plain, layout))

    def test_does_not_prefer_plain_numeric_rows_without_table_hint(self):
        plain = "Method 2020\nDataset 2021"
        layout = "Method\nDataset\n2020\n2021"
        self.assertFalse(
            _should_prefer_plain(plain, layout, allow_structured_rows=False)
        )


class ResNetPaperFigureTest(unittest.TestCase):
    """Regression: ResNet PDF (arXiv:1512.03385) vector figures and captions."""

    def test_resnet_figures_and_captions(self):
        import os

        from docreader.parser.pdf_parser import PDFParser

        for path in (
            os.path.join(
                os.path.dirname(__file__),
                "..",
                "..",
                "testdata",
                "rag_test",
                "pdf_en",
                "resnet.pdf",
            ),
            "/tmp/resnet.pdf",
        ):
            if os.path.isfile(path):
                break
        else:
            self.skipTest("resnet.pdf not available")

        with open(path, "rb") as f:
            doc = PDFParser(file_name="resnet.pdf", file_type="pdf").parse_into_text(
                f.read()
            )
        self.assertGreater(doc.metadata.get("vector_figure_count", 0), 0)
        self.assertIn("![", doc.content)
        self.assertIn("Figure 2. Residual learning", doc.content)
        self.assertNotIn("arXiv:", doc.content)
        fig2 = doc.content.find("Figure 2. Residual learning")
        before = doc.content[max(0, fig2 - 120) : fig2]
        self.assertIn("![", before)
        self.assertNotIn("identity", before)


class Gpt3PaperLayoutTest(unittest.TestCase):
    """Regression: arXiv GPT-3 paper title page must not be one-glyph-per-line."""

    def test_gpt3_page0_title_and_authors(self):
        import os

        import pypdfium2 as pdfium
        import pypdfium2.raw as pdfium_r

        from docreader.parser.pdf_parser import PDFParser, _extract_layout_text

        pdf_path = os.path.join(
            os.path.dirname(__file__),
            "..",
            "..",
            "testdata",
            "rag_test",
            "pdf_en",
            "gpt3.pdf",
        )
        if not os.path.isfile(pdf_path):
            self.skipTest("gpt3.pdf not in testdata")
        with open(pdf_path, "rb") as f:
            content = f.read()
        with pdfium.PdfDocument(content) as pdf:
            page = pdf[0]
            try:
                layout = _extract_layout_text(page, pdfium_r)
            finally:
                page.close()
        # Margin sidebar must not appear as one-glyph-per-line prefix.
        self.assertNotRegex(layout[:300], r"^0\n2\n0\n2")
        self.assertIn("Language Models are Few-Shot Learners", layout)
        self.assertIn("Tom B. Brown", layout)

        doc = PDFParser(file_name="gpt3.pdf", file_type="pdf").parse_into_text(content)
        self.assertIn("Language Models are Few-Shot Learners", doc.content)
        self.assertIn("Tom B. Brown", doc.content[:1200])
        self.assertIn("[DL15, MBXS17, PNZtY18]", doc.content)
        self.assertIn("task-specific architectures), and more recently", doc.content)
        self.assertNotIn("k ifi hi d l", doc.content)


class ScanEnglishDictLayoutTest(unittest.TestCase):
    """Regression: Google Books-style PDFs lose spaces without gap inference."""

    def test_scan_en_dict_page0_has_word_spaces(self):
        import os

        import pypdfium2 as pdfium
        import pypdfium2.raw as pdfium_r

        from docreader.parser.pdf_parser import _extract_layout_text

        pdf_path = os.path.join(
            os.path.dirname(__file__),
            "..",
            "..",
            "testdata",
            "rag_test",
            "pdf_scan",
            "scan_en_dict.pdf",
        )
        if not os.path.isfile(pdf_path):
            self.skipTest("scan_en_dict.pdf not in testdata")
        with open(pdf_path, "rb") as f:
            pdf = pdfium.PdfDocument(f.read())
        try:
            text = _extract_layout_text(pdf[0], pdfium_r)
        finally:
            pdf.close()
        self.assertIn("This is a digital copy of a book", text)
        self.assertNotIn("Thisisadigitalcopyofabook", text)


class MixedGlyphHeightLayoutTest(unittest.TestCase):
    """Regression: one line must not split by letter shape (tight glyph boxes)."""

    def test_apostrophe_and_ascenders_stay_on_one_line(self):
        import pypdfium2 as pdfium
        import pypdfium2.raw as pdfium_r

        from docreader.parser.pdf_parser import _extract_layout_text
        from docreader.tests.test_source_locator_pdf import pdf_fixture

        text = "Lumiere's camera was portable and quickly set up by day."
        pdf = pdfium.PdfDocument(pdf_fixture([{"lines": [(text, 60, 700)]}]))
        try:
            layout = _extract_layout_text(pdf[0], pdfium_r)
        finally:
            pdf.close()
        self.assertEqual(layout.strip(), text.replace("'", "\u2019"))

    def test_words_positioned_without_space_glyphs_are_spaced(self):
        import pypdfium2 as pdfium
        import pypdfium2.raw as pdfium_r

        from docreader.parser.pdf_parser import _extract_layout_text
        from docreader.tests.test_source_locator_pdf import pdf_fixture

        # Each word is its own text object at Helvetica 14pt metrics, one
        # space width apart, as LaTeX and OCR text layers emit them.
        words = [("Tom", 60.0, 700), ("B.", 91.9, 700), ("Brown", 109.0, 700)]
        pdf = pdfium.PdfDocument(pdf_fixture([{"lines": words}]))
        try:
            layout = _extract_layout_text(pdf[0], pdfium_r)
        finally:
            pdf.close()
        self.assertEqual(layout.strip(), "Tom B. Brown")


class PDFRouterIntegrationTest(unittest.TestCase):
    def test_well_formed_plain_text_does_not_restore_outside_cropbox_text(self):
        import pypdfium2 as pdfium

        from docreader.parser.pdf_parser import _extract_page_text, _plain_is_well_formed
        from docreader.tests.test_source_locator_pdf import pdf_fixture

        visible = "Visible source evidence remains inside crop boundary"
        outside = "Outside-note"
        content = pdf_fixture(
            [
                {
                    "crop": "/CropBox [100 100 500 700]",
                    "lines": [(visible, 150, y) for y in (600, 560, 520, 480, 440)]
                    + [(outside, 10, 300)],
                }
            ]
        )
        with pdfium.PdfDocument(content) as pdf:
            page = pdf[0]
            try:
                plain = _extract_page_text(page)
            finally:
                page.close()
        self.assertIn(outside, plain)
        self.assertTrue(_plain_is_well_formed(plain))

        doc = PDFParser(
            file_name="cropped-text.pdf", file_type="pdf", pdf_force_scanned=False
        ).parse_into_text(content)
        self.assertIn(visible, doc.content)
        self.assertNotIn(outside, doc.content)

    def test_image_only_pdf_routes_to_scanned(self):
        pdf_bytes = _make_image_only_pdf(2)
        doc = PDFParser(file_name="imgonly.pdf", file_type="pdf").parse_into_text(
            pdf_bytes
        )

        self.assertEqual(doc.metadata["image_source_type"], "scanned_pdf")
        self.assertEqual(doc.metadata["page_count"], 2)
        self.assertEqual(doc.metadata["scanned_page_count"], 2)
        self.assertEqual(len(doc.images), 2)
        self.assertIn("images/imgonly_page_1.jpg", doc.images)
        self.assertIn("![imgonly_page_1.jpg](images/imgonly_page_1.jpg)", doc.content)
        # JPEG magic bytes after decoding.
        import base64

        self.assertTrue(
            base64.b64decode(doc.images["images/imgonly_page_1.jpg"]).startswith(
                b"\xff\xd8"
            )
        )

    def test_malformed_pdf_raises_after_fallback(self):
        # Routing fails to open the PDF, falls back to full rendering which also
        # fails on garbage input; the error surfaces to the caller.
        with self.assertRaises(Exception):
            PDFParser(file_name="broken.pdf", file_type="pdf").parse_into_text(
                b"not a pdf"
            )


class ForceScannedTest(unittest.TestCase):
    """Tests for the force-scanned PDF parsing mode."""

    def test_default_text_pdf_is_not_force_scanned(self):
        """Without any override, a text PDF should NOT use scanned mode."""
        parser = PDFParser(file_name="normal.pdf", file_type="pdf")
        self.assertFalse(parser._force_scanned)

    def test_force_scanned_via_kwarg_true(self):
        """Per-upload override pdf_force_scanned=true enables scanned mode."""
        parser = PDFParser(
            file_name="test.pdf", file_type="pdf", pdf_force_scanned="true"
        )
        self.assertTrue(parser._force_scanned)

    def test_force_scanned_via_kwarg_false(self):
        """Per-upload override pdf_force_scanned=false disables scanned mode."""
        parser = PDFParser(
            file_name="test.pdf", file_type="pdf", pdf_force_scanned="false"
        )
        self.assertFalse(parser._force_scanned)

    def test_force_scanned_via_kwarg_overrides_env(self, monkeypatch=None):
        """Per-upload override takes priority over global env var."""
        import docreader.parser.pdf_parser as pdf_mod

        old = pdf_mod.FORCE_SCANNED_PDF
        try:
            pdf_mod.FORCE_SCANNED_PDF = True
            # Explicit false override should win over env=true
            parser = PDFParser(
                file_name="test.pdf", file_type="pdf", pdf_force_scanned="false"
            )
            self.assertFalse(parser._force_scanned)
        finally:
            pdf_mod.FORCE_SCANNED_PDF = old

    def test_force_scanned_via_env(self):
        """Global env variable enables force scanned when no override."""
        import docreader.parser.pdf_parser as pdf_mod

        old = pdf_mod.FORCE_SCANNED_PDF
        try:
            pdf_mod.FORCE_SCANNED_PDF = True
            parser = PDFParser(file_name="test.pdf", file_type="pdf")
            self.assertTrue(parser._force_scanned)
        finally:
            pdf_mod.FORCE_SCANNED_PDF = old

    def test_force_scanned_output_is_scanned_pdf(self):
        """Force-scanned mode produces scanned_pdf metadata and image refs."""
        pdf_bytes = _make_image_only_pdf(2)
        parser = PDFParser(
            file_name="forced.pdf", file_type="pdf", pdf_force_scanned="true"
        )
        doc = parser.parse_into_text(pdf_bytes)
        self.assertEqual(doc.metadata.get("image_source_type"), "scanned_pdf")
        self.assertEqual(doc.metadata.get("page_count"), 2)
        self.assertEqual(doc.metadata.get("scanned_page_count"), 2)
        self.assertEqual(doc.metadata.get("text_page_count"), 0)
        self.assertEqual(doc.metadata.get("embedded_image_count"), 0)
        self.assertEqual(doc.metadata.get("vector_figure_count"), 0)
        self.assertIn("![forced_page_1.jpg]", doc.content)
        self.assertIn("![forced_page_2.jpg]", doc.content)
        self.assertEqual(len(doc.images), 2)


if __name__ == "__main__":
    unittest.main()
