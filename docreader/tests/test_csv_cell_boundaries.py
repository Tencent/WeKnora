import csv
import unittest
from unittest.mock import patch

from docreader.parser.parser import Parser


class CSVCellBoundaryTests(unittest.TestCase):
    def test_long_ticket_stays_in_one_cell_without_changing_the_csv_limit(self):
        limit = csv.field_size_limit()
        text = "x" * 131073
        data = (
            "Ticket,Description,Priority\r\n"
            f'007,"{text}, ""left|right""\r\nnext",NA\r\n'
            "008,Retained,P2\r\n"
        ).encode()
        expected = (
            "| Ticket | Description | Priority |\n| --- | --- | --- |\n"
            f'| 007 | {text}, "left\\|right"<br />next | NA |\n'
            "| 008 | Retained | P2 |"
        )
        for engine in ("", "builtin", "markitdown"):
            with self.subTest(engine=engine):
                with patch.object(
                    csv, "field_size_limit", return_value=limit
                ) as setting:
                    result = Parser().parse_file("tickets.csv", "csv", data, engine)
                self.assertEqual(result.content, expected)
                self.assertTrue(all(not call.args for call in setting.call_args_list))

    def test_long_utf16_description_keeps_duplicate_headers_and_ragged_rows(self):
        description = "操作记录。" * 27000
        data = f"描述,ID,ID\n{description},NULL,0002,extra\n短,0\n".encode("utf-16")
        result = Parser().parse_file("codes.csv", "csv", data)
        self.assertEqual(
            result.content,
            "| 描述 | ID | ID |\n| --- | --- | --- |\n"
            f"| {description} | NULL | 0002 |\n| 短 | 0 |  |",
        )

    def test_pipe_and_multiline_cells_stay_in_one_column_and_row(self):
        data = b'"Name|code",Notes\r\nPump,"left|right"\r\nValve,"line one\r\nline two"\r\n'
        for engine in ["", "builtin", "markitdown"]:
            with self.subTest(engine=engine):
                result = Parser().parse_file("records.csv", "csv", data, engine)
                self.assertEqual(
                    result.content,
                    "| Name\\|code | Notes |\n| --- | --- |\n"
                    "| Pump | left\\|right |\n| Valve | line one<br />line two |",
                )

    def test_existing_row_width_policy_is_preserved(self):
        result = Parser().parse_file("ragged.csv", "csv", b"A,B\nx,y,z\nshort\n")
        self.assertEqual(
            result.content, "| A | B |\n| --- | --- |\n| x | y |\n| short |  |"
        )

    def test_backslashes_before_pipes_cannot_reopen_a_cell_boundary(self):
        result = Parser().parse_file(
            "slashes.csv", "csv", b'A,B\nx,"C:\\folder\\|value"\n'
        )
        self.assertIn("C:\\\\folder\\\\\\|value", result.content)

    def test_encoding_and_plain_inputs_keep_their_values(self):
        for encoding in ["utf-8", "utf-16"]:
            with self.subTest(encoding=encoding):
                raw = "名称,值\n编号,00123\n状态,N/A\n".encode(encoding)
                result = Parser().parse_file("encoded.csv", "csv", raw)
                self.assertIn("| 名称 | 值 |", result.content)
                self.assertIn("| 编号 | 00123 |", result.content)
                self.assertIn("| 状态 | N/A |", result.content)
        self.assertEqual(Parser().parse_file("empty.csv", "csv", b"").content, "")
        self.assertEqual(
            Parser().parse_file("plain.csv", "csv", b"A,B\nx,2\n").content,
            "| A | B |\n| --- | --- |\n| x | 2 |",
        )
