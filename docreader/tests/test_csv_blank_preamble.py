import unittest

from docreader.parser.markitdown_parser import StdMarkitdownParser


class CSVBlankPreambleTest(unittest.TestCase):
    def test_csv_upload_skips_blank_lines_before_the_header(self):
        parser = StdMarkitdownParser(file_name="stock.csv", file_type="csv")

        document = parser.parse_into_text(b"\r\n\r\nItem,Quantity\r\nFeed,8\r\n")

        self.assertEqual(
            document.content.strip(),
            "| Item | Quantity |\n| --- | --- |\n| Feed | 8 |",
        )

    def test_csv_upload_preserves_empty_fields_in_the_header(self):
        parser = StdMarkitdownParser(file_name="stock.csv", file_type="csv")

        document = parser.parse_into_text(b"\n,Quantity\nFeed,8\n")

        self.assertEqual(
            document.content.strip(),
            "|  | Quantity |\n| --- | --- |\n| Feed | 8 |",
        )
