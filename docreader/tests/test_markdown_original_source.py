"""Original Markdown must remain alignable without guessing source offsets."""

import unittest

from docreader.parser.markdown_parser import MarkdownParser


class MarkdownOriginalSourceTest(unittest.TestCase):
    def test_uploaded_table_is_verbatim_with_bom_crlf_and_technical_fields(self):
        raw = (
            "\ufeff# Controlled CRLF source\r\n\r\nReleaseLocator5cb001\r\n\r\n"
            "| RowID | Code | Rate |\r\n|---|---|---|\r\n| R1 | 00123 | 12.50% |\r\n\r\n"
            "Technical: NTOS_01::read(); a.b/c-d\r\n"
        )
        for config in (
            {"file_name": "original.md"},
            {"file_name": "original.MD"},
            {"file_type": "md"},
            {"file_type": ".markdown"},
        ):
            with self.subTest(config=config):
                document = MarkdownParser(**config).parse(raw.encode())
                self.assertEqual(document.content, raw)
                self.assertEqual(document.images, {})

    def test_existing_non_markdown_conversion_still_formats_tables(self):
        raw = "|Name|ID|\n|---|---|\n|NTOS|00123|"
        for source_type in ("html", "docx", "pdf", ""):
            with self.subTest(source_type=source_type):
                document = MarkdownParser(file_type=source_type).parse(raw.encode())
                self.assertIn("| Name | ID |", document.content)
                self.assertIn("| NTOS | 00123 |", document.content)

    def test_original_preserves_empty_escaped_cells_and_literal_fences(self):
        raw = (
            "\n\n|Key|Value|Empty|\n|---|---|---|\n"
            "|R1|a\\|b, 2026-12-04, 00123, 12.50%||\n\n"
            "```text\n|not|a table|\n|---|---|\nNTOS_01::read();\n```\n\n"
        )
        document = MarkdownParser(file_type="md").parse(raw.encode())
        self.assertEqual(document.content, raw)
        self.assertEqual(document.images, {})

    def test_original_mode_does_not_mutate_the_conversion_pipeline(self):
        raw = "|Name|ID|\n|---|---|\n|NTOS|00123|"
        original = MarkdownParser(file_type="md")
        converted = MarkdownParser(file_type="html")
        self.assertEqual(original.parse(raw.encode()).content, raw)
        self.assertIn("| Name | ID |", converted.parse(raw.encode()).content)
        self.assertEqual(original.parse(raw.encode()).content, raw)


if __name__ == "__main__":
    unittest.main()
