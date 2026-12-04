"""Unchanged-contract native PDF evidence, also runnable on the pre-fix tree."""
import unittest
from unittest.mock import patch

import pypdfium2 as pdfium
import pypdfium2.raw as pdfium_raw

from docreader.parser.pdf_parser import PDFParser, _extract_layout_text, _postprocess_pdf_text
from docreader.tests.test_source_locator_pdf import pdf_fixture


class NumericPDFFidelityContract(unittest.TestCase):
    def parse(self, pages):
        with patch("docreader.parser.pdf_parser.SOURCE_BOXES", True):
            return PDFParser(file_name="numeric-contract.pdf", pdf_force_scanned=False).parse_into_text(pdf_fixture(pages))

    def test_numeric_body_values_are_not_page_numbers(self):
        result = _postprocess_pdf_text("Quantity\n124\n237\n68\n91\nEnd of inventory.")
        for value in ("124", "237", "68", "91"):
            self.assertIn(value, result, "retain original numeric table values")

    def test_numeric_rows_and_identifiers_survive_before_figure(self):
        result = _postprocess_pdf_text("Header\nSKU 00123\nRate 13%\nFigure 1. Diagram\nAfter")
        self.assertIn("SKU 00123", result)
        self.assertIn("Rate 13%", result)

    def test_filtered_content_is_not_restored_from_plain(self):
        visible = "Visible text inside the crop boundary remains independent original evidence."
        hidden = "Outside note"
        doc = self.parse([{
            "crop": "/CropBox [100 100 500 700]",
            "lines": [(visible, 150, y) for y in (600, 560, 520, 480, 440)] + [(hidden, 10, 300)],
        }])
        self.assertIn("Visible text", doc.content)
        self.assertNotIn(hidden, doc.content, "plain fallback must not restore excluded glyphs")

    def test_reversed_crop_preserves_source_region(self):
        for crop in ("[100 700 500 100]", "[500 100 100 700]", "[500 700 100 100]"):
            with self.subTest(crop=crop):
                doc = self.parse([{
                    "crop": "/CropBox " + crop, "rotation": 90,
                    "lines": [("Visible text inside the crop boundary.", 150, 600), ("Outside note", 10, 300)],
                }])
                self.assertIn("Visible text", doc.content)
                self.assertNotIn("Outside note", doc.content)
                loc = next(b["locator"] for b in doc.source_blocks if b["locator"].get("bbox"))
                x0, y0, x1, y1 = loc["bbox"]
                self.assertEqual(loc["page"], 1)
                self.assertTrue(0.8 < x0 < x1 <= 1 and 0 <= y0 < y1 <= 1)

    def test_mixed_glyph_heights_stay_on_one_line(self):
        text = "Lumiere's camera was portable and quickly set up by day."
        with pdfium.PdfDocument(pdf_fixture([{"lines": [(text, 60, 700)]}])) as pdf:
            page = pdf[0]
            try:
                result = _extract_layout_text(page, pdfium_raw)
            finally:
                page.close()
        self.assertEqual(result.strip(), text.replace("'", "\u2019"))

    def test_positioned_words_keep_their_spacing(self):
        with pdfium.PdfDocument(pdf_fixture([{"lines": [
            ("Tom", 60.0, 700), ("B.", 91.9, 700), ("Brown", 109.0, 700),
        ]}])) as pdf:
            page = pdf[0]
            try:
                result = _extract_layout_text(page, pdfium_raw)
            finally:
                page.close()
        self.assertEqual(result.strip(), "Tom B. Brown")

    def test_filtered_layout_failure_refuses_unsafe_plain_fallback(self):
        with pdfium.PdfDocument(pdf_fixture([{
            "crop": "/CropBox [100 100 500 700]",
            "lines": [("Visible original evidence", 150, 600), ("Outside note", 10, 300)],
        }])) as pdf:
            page = pdf[0]
            try:
                with patch("docreader.parser.pdf_parser._chars_to_layout_markdown", side_effect=RuntimeError("synthetic layout failure")):
                    with self.assertRaisesRegex(ValueError, "hidden/off-page text filtering"):
                        _extract_layout_text(page, pdfium_raw)
            finally:
                page.close()

    def test_ordinary_source_text_and_locator_remain_available(self):
        text = "Ordinary source evidence retains its original page location."
        doc = self.parse([{"lines": [(text, 60, 700)]}])
        self.assertIn(text, doc.content)
        self.assertTrue(any(b["locator"].get("page") == 1 for b in doc.source_blocks))


if __name__ == "__main__":
    unittest.main()
