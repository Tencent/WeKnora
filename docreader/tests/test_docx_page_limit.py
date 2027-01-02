"""The DOCX page limit applies to the primary MarkItDown path, not only the fallback."""

import unittest
from io import BytesIO

from docx import Document
from docx.enum.text import WD_BREAK
from docx.oxml import OxmlElement

from docreader.parser.docx2_parser import Docx2Parser


def make_docx(page_breaks):
    """Build a DOCX whose paragraphs are FIRST, SECOND, THIRD, FOURTH.

    `page_breaks` maps a paragraph index to "rendered" (a
    `w:lastRenderedPageBreak` inside the run) or "break" (a `w:br` with
    `w:type="page"`), the two page-boundary markers the limit recognizes.
    """
    document = Document()
    for index, text in enumerate(["FIRST", "SECOND", "THIRD", "FOURTH"]):
        paragraph = document.add_paragraph(text)
        break_kind = page_breaks.get(index)
        if break_kind == "rendered":
            paragraph.runs[-1]._element.append(OxmlElement("w:lastRenderedPageBreak"))
        elif break_kind == "break":
            paragraph.runs[-1].add_break(WD_BREAK.PAGE)
    buffer = BytesIO()
    document.save(buffer)
    return buffer.getvalue()


class DocxPageLimitTests(unittest.TestCase):
    def parse(self, content, max_pages):
        return Docx2Parser(
            file_name="t.docx", file_type="docx", max_pages=max_pages
        ).parse_into_text(content)

    def test_primary_parser_drops_content_past_the_page_limit(self):
        content = make_docx({1: "rendered", 2: "rendered"})

        result = self.parse(content, 1)

        self.assertIn("FIRST", result.content)
        self.assertIn("SECOND", result.content)
        self.assertNotIn("THIRD", result.content)
        self.assertNotIn("FOURTH", result.content)

    def test_primary_parser_counts_a_manual_page_break(self):
        content = make_docx({1: "break"})

        result = self.parse(content, 1)

        self.assertIn("FIRST", result.content)
        self.assertIn("SECOND", result.content)
        self.assertNotIn("THIRD", result.content)

    def test_zero_limit_keeps_every_paragraph(self):
        content = make_docx({1: "rendered", 2: "rendered"})

        result = self.parse(content, 0)

        for text in ["FIRST", "SECOND", "THIRD", "FOURTH"]:
            self.assertIn(text, result.content)


if __name__ == "__main__":
    unittest.main()
