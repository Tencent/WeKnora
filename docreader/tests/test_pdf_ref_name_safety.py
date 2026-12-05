"""Image references must survive file names that carry Markdown syntax.

A scanned PDF rendered through ``PDFScannedParser`` names each page image after
the upload, so every page contributes a reference shaped like
``![<stem>_page_1.jpg](images/<stem>_page_1.jpg)``. When the stem holds an
unpaired half-width paren -- ``报价（2024-2028).pdf`` is what a Chinese IME
produces when only the closing bracket comes out half-width -- the ``)`` closes
the destination early and the reference degrades to ``images/报价（2024-2028``.
The Go resolver looks references up verbatim against the image map, so the
lookup misses, the page image is never stored, and OCR has nothing to read
(#6130).
"""

import io
import unittest

import pypdfium2 as pdfium

from docreader.parser.pdf_parser import (
    PDFScannedParser,
    _inject_figure_markdown_before_captions,
    _markdown_safe_stem,
)

MIXED_PAREN_NAME = "某某报价（2024年05月09日-2028年05月8日).pdf"


def _blank_pdf() -> bytes:
    pdf = pdfium.PdfDocument.new()
    try:
        pdf.new_page(200, 200)
        with io.BytesIO() as buf:
            pdf.save(buf)
            return buf.getvalue()
    finally:
        pdf.close()


class MarkdownSafeStemTest(unittest.TestCase):
    def test_unpaired_half_width_close_paren_is_encoded(self):
        self.assertEqual(
            _markdown_safe_stem(MIXED_PAREN_NAME),
            "某某报价（2024年05月09日-2028年05月8日%29",
        )

    def test_matched_half_width_parens_are_encoded_too(self):
        # Pairing happens to work today, but the reference is still fragile:
        # the alt text and any later normalisation can unbalance it.
        self.assertEqual(_markdown_safe_stem("a(1).pdf"), "a%281%29")

    def test_full_width_parens_are_left_alone(self):
        # Full-width brackets carry no Markdown meaning, and encoding them
        # would triple the byte length of every Chinese reference.
        self.assertEqual(_markdown_safe_stem("a（1）.pdf"), "a（1）")

    def test_plain_names_are_unchanged(self):
        self.assertEqual(
            _markdown_safe_stem("quarterly-report.pdf"), "quarterly-report"
        )

    def test_missing_name_falls_back_to_document(self):
        self.assertEqual(_markdown_safe_stem(""), "document")

    def test_percent_is_encoded_so_encoding_stays_reversible(self):
        # Without this, a name that already contains "%28" would be
        # indistinguishable from an encoded "(".
        self.assertEqual(_markdown_safe_stem("100%.pdf"), "100%25")


class ScannedPageReferenceTest(unittest.TestCase):
    def test_reference_matches_the_stored_image_key(self):
        parser = PDFScannedParser(file_name=MIXED_PAREN_NAME)
        document = parser.parse_into_text(_blank_pdf())

        self.assertEqual(len(document.images), 1)
        ref_path = next(iter(document.images))
        stem = _markdown_safe_stem(MIXED_PAREN_NAME)
        self.assertEqual(document.content, f"![{stem}_page_1.jpg]({ref_path})")
        self.assertEqual(ref_path, f"images/{stem}_page_1.jpg")

    def test_reference_has_one_balanced_paren_pair(self):
        # The destination must not close before the parser reaches its own
        # terminator, otherwise the path the resolver sees is a prefix.
        parser = PDFScannedParser(file_name=MIXED_PAREN_NAME)
        document = parser.parse_into_text(_blank_pdf())

        destination = document.content.split("](", 1)[1]
        self.assertTrue(destination.endswith(")"))
        self.assertNotIn(")", destination[:-1])


class FigureCaptionReferenceTest(unittest.TestCase):
    def test_figure_reference_keeps_the_whole_path(self):
        stem = _markdown_safe_stem(MIXED_PAREN_NAME)
        ref_path = f"images/{stem}_p1_fig1.jpg"
        markdown = _inject_figure_markdown_before_captions(
            "Figure 1. Revenue by quarter",
            [(ref_path, "AAAA", 0.0, "Figure 1. Revenue by quarter")],
        )

        destination = markdown.split("](", 1)[1].split("\n", 1)[0]
        self.assertEqual(destination, f"{ref_path})")


if __name__ == "__main__":
    unittest.main()
