"""Literal image examples in indented code blocks must survive extraction.

CommonMark gives a line indented by four columns the same standing as a fenced
block: it is code, and nothing inside it is an image. ``_transform_outside_fences``
only knew about fences, so a ``![example](data:image/png;base64,...)`` written
four spaces deep was decoded, stored as an attachment the document never had,
and rewritten to ``images/<uuid>.png`` in the source (#6306).

The guard has to stay conservative. An indented line is also how a paragraph
continues after a list marker, and dropping a real image there would be worse
than the bug being fixed, so the tests below pin both directions.
"""

import unittest

from docreader.parser.markdown_parser import MarkdownImageUtil, MarkdownParser

PNG_B64 = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4"
    "z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
)
IMAGE = f"![example](data:image/png;base64,{PNG_B64})"
REAL_IMAGE = f"![real](data:image/png;base64,{PNG_B64})"


def _parse(raw: str):
    return MarkdownParser(file_name="example.md").parse(raw.encode())


class IndentedCodeBlockTest(unittest.TestCase):
    def test_four_space_block_is_left_alone(self):
        raw = "    " + IMAGE
        self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))

    def test_tab_indented_block_is_left_alone(self):
        raw = "\t" + IMAGE
        self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))

    def test_block_at_document_start_is_left_alone(self):
        raw = "    " + IMAGE + "\n"
        document = _parse(raw)
        self.assertEqual(document.content, raw)
        self.assertEqual(document.images, {})

    def test_blank_line_inside_the_block_does_not_end_it(self):
        first = "    " + IMAGE
        second = "    " + IMAGE
        raw = f"{first}\n\n{second}\n"
        document = _parse(raw)
        self.assertEqual(document.content, raw)
        self.assertEqual(document.images, {})

    def test_block_after_paragraph_with_blank_line_is_code(self):
        raw = f"Example:\n\n    {IMAGE}\n"
        document = _parse(raw)
        self.assertEqual(document.content, raw)
        self.assertEqual(document.images, {})

    def test_crlf_block_is_preserved(self):
        raw = f"    {IMAGE}\r\n"
        self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))

    def test_block_inside_block_quote_is_code(self):
        raw = f">     {IMAGE}"
        self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))

    def test_marker_without_trailing_space_is_not_a_list_item(self):
        for marker in ("-", "1."):
            raw = f"{marker}not-a-list\n\n    {IMAGE}"
            with self.subTest(marker=marker):
                document = _parse(raw)
                self.assertEqual(document.content, raw)
                self.assertEqual(document.images, {})


class RealImagesStillExtractedTest(unittest.TestCase):
    def test_indented_code_right_after_a_heading_is_code(self):
        # A heading leaves no paragraph open, so four columns after it are code
        # without an intervening blank line.
        raw = f"# Example\n    {IMAGE}\n\n{REAL_IMAGE}"
        document = _parse(raw)
        self.assertEqual(len(document.images), 1)
        self.assertTrue(document.content.startswith(f"# Example\n    {IMAGE}\n\n"))

    def test_list_item_content_indent_sets_the_code_threshold(self):
        # Six columns are four past a two-column item, so they are code; four
        # columns are only two past it, so they are the item's paragraph.
        code = "      " + IMAGE
        prose = "    " + REAL_IMAGE
        raw = f"- item\n\n{code}\n\n- item\n\n{prose}"
        document = _parse(raw)
        self.assertEqual(len(document.images), 1)
        self.assertIn(code, document.content)
        self.assertNotIn(REAL_IMAGE, document.content)

    def test_ordinary_image_is_extracted(self):
        document = _parse(IMAGE)
        self.assertEqual(len(document.images), 1)

    def test_code_block_does_not_shadow_a_real_image(self):
        raw = f"    {IMAGE}\n\n{IMAGE}"
        document = _parse(raw)
        self.assertEqual(len(document.images), 1)
        path, payload = next(iter(document.images.items()))
        self.assertIn(f"![example]({path})", document.content)
        self.assertTrue(document.content.startswith(f"    {IMAGE}\n\n"))
        self.assertEqual(payload, PNG_B64)

    def test_indented_paragraph_continuation_is_not_code(self):
        # No blank line: this continues the paragraph and is rendered inline.
        raw = f"Example:\n    {IMAGE}"
        document = _parse(raw)
        self.assertEqual(len(document.images), 1)

    def test_list_marker_keeps_the_indented_text_a_paragraph(self):
        for marker in ("-", "*", "+", "1.", "2)"):
            raw = f"{marker} item\n\n    {IMAGE}"
            with self.subTest(marker=marker):
                document = _parse(raw)
                self.assertEqual(len(document.images), 1)

    def test_second_paragraph_of_a_list_item_keeps_its_image(self):
        raw = f"- item\n\n    first paragraph\n\n    {IMAGE}"
        document = _parse(raw)
        self.assertEqual(len(document.images), 1)

    def test_nested_list_continuation_keeps_its_image(self):
        raw = f"- outer\n  - inner\n\n    {IMAGE}"
        document = _parse(raw)
        self.assertEqual(len(document.images), 1)

    def test_tab_stop_indent_inside_list_item_is_not_code(self):
        # "- item" has content column 2. Two spaces then a tab advances to
        # column 4 (only 2 past the content column), so this is a paragraph
        # continuation; treating tabs as a flat +4 would misclassify it as code.
        raw = f"- item\n\n  \t{IMAGE}"
        document = _parse(raw)
        self.assertEqual(len(document.images), 1)

    def test_tab_after_marker_sets_the_item_content_column(self):
        # The tab after "-" advances from column 1 to the 4-column stop, so the
        # content column is 4 and 8 columns is four past it: indented code.
        raw = f"-\titem\n\n        {IMAGE}"
        document = _parse(raw)
        self.assertEqual(document.content, raw)
        self.assertEqual(document.images, {})


class IssueSampleTest(unittest.TestCase):
    def test_the_four_documented_cases(self):
        one_code_block = "    " + IMAGE
        counts = [
            len(_parse(one_code_block).images),
            len(_parse("\t" + IMAGE).images),
            len(_parse(IMAGE).images),
            len(_parse(f"{one_code_block}\n\n{IMAGE}").images),
        ]
        self.assertEqual(counts, [0, 0, 1, 1])


if __name__ == "__main__":
    unittest.main()
