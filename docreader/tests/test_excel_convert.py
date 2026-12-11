import io
import unittest
import zipfile
from pathlib import Path
from unittest.mock import patch

from docreader.parser.excel_convert import convert_excel_to_xlsx_bytes


class ExcelConvertTests(unittest.TestCase):
    def test_default_xlsx_suffix_can_return_the_converted_workbook(self):
        def workbook(content):
            buffer = io.BytesIO()
            with zipfile.ZipFile(buffer, "w") as archive:
                archive.writestr("xl/workbook.xml", content)
            return buffer.getvalue()

        converted = workbook("converted")

        with (
            patch(
                "docreader.parser.excel_convert.find_soffice",
                return_value="soffice",
            ),
            patch("docreader.parser.excel_convert.SandboxExecutor") as executor,
        ):

            def convert(command):
                output_dir = Path(command[command.index("--outdir") + 1])
                (output_dir / "source.xlsx").write_bytes(converted)
                return b"", b"", 0

            executor.return_value.execute_in_sandbox.side_effect = convert
            result = convert_excel_to_xlsx_bytes(workbook("input"), suffix=".xlsx")

        self.assertEqual(result, converted)


if __name__ == "__main__":
    unittest.main()
