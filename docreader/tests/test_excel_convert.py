import unittest

from docreader.parser.excel_convert import detect_excel_format, normalize_excel_bytes


class ExcelDetectionTests(unittest.TestCase):
    def test_incomplete_zip_is_reported_as_an_unrecognized_spreadsheet(self):
        content = b"PK\x03\x04this is not a complete zip archive"

        self.assertIsNone(detect_excel_format(content))
        with self.assertRaisesRegex(ValueError, "Unrecognized Excel file format"):
            normalize_excel_bytes(content)


if __name__ == "__main__":
    unittest.main()
