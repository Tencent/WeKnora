import io
import unittest
from datetime import datetime

import openpyxl

from docreader.parser.parser import Parser


class MarkitdownExcelTextTests(unittest.TestCase):
    def test_distinct_inventory_rows_keep_their_text_on_every_sheet(self):
        workbook = openpyxl.Workbook()
        workbook.active.title = "Warehouse"
        shipped = datetime(2026, 12, 30)
        for sheet in (workbook.active, workbook.create_sheet("Outlet")):
            sheet.append(["SKU", "Batch", "Status", "Qty", "Shipped"])
            sheet.append(["00123", "1e5", "N/A", 2, shipped])
            sheet.append(["123", "100000", "NULL", 2, shipped])
            sheet.append(["00456", "2e5", None, 0, shipped])
        buf = io.BytesIO()
        workbook.save(buf)
        workbook.close()

        result = Parser().parse_file("stock.xlsx", "xlsx", buf.getvalue(), "markitdown")

        self.assertIn("## Warehouse", result.content)
        self.assertIn("## Outlet", result.content)
        self.assertEqual(
            result.content.count("| 00123 | 1e5 | N/A | 2 | 2026-12-30 |"), 2
        )
        self.assertEqual(
            result.content.count("| 123 | 100000 | NULL | 2 | 2026-12-30 |"), 2
        )
        self.assertEqual(result.content.count("| 00456 | 2e5 |  | 0 | 2026-12-30 |"), 2)
