import io
import unittest

from openpyxl import Workbook, load_workbook

from docreader.parser.xlsx_merge import fill_merged_cells_xlsx


class MergeLiteralTests(unittest.TestCase):
    def workbook(self, value, data_type=None, number_format=None, merge=True):
        wb = Workbook()
        ws = wb.active
        ws['A1'] = value
        if data_type:
            ws['A1'].data_type = data_type
        if number_format:
            ws['A1'].number_format = number_format
        if merge:
            ws.merge_cells('A1:B2')
        stream = io.BytesIO()
        wb.save(stream)
        return stream.getvalue()

    def test_preserves_text_and_error_types(self):
        for value, kind in [('普通文本', 's'), ('=1+2', 's'), ('#N/A', 's'), ('#N/A', 'e')]:
            with self.subTest(value=value, kind=kind):
                source = self.workbook(value, kind)
                result = fill_merged_cells_xlsx(source)
                wb = load_workbook(io.BytesIO(result), data_only=False)
                for row in wb.active.iter_rows(min_row=1, max_row=2, max_col=2):
                    for cell in row:
                        self.assertEqual(cell.value, value)
                        self.assertEqual(cell.data_type, kind)
                original = load_workbook(io.BytesIO(source), data_only=False)
                self.assertEqual(str(next(iter(original.active.merged_cells.ranges))), 'A1:B2')

    def test_percentage_and_formula_input_unchanged(self):
        source = self.workbook(0.125, number_format='0.0%')
        result = fill_merged_cells_xlsx(source, percent_as_text=True)
        self.assertEqual(load_workbook(io.BytesIO(result)).active['B2'].value, '12.5%')
        self.assertEqual(load_workbook(io.BytesIO(source)).active['A1'].value, 0.125)
        # Existing reader semantics use cached formula values. Formula source
        # bytes and formula type must remain unchanged by temporary expansion.
        formula = self.workbook('=1+2')
        fill_merged_cells_xlsx(formula)
        cell = load_workbook(io.BytesIO(formula), data_only=False).active['A1']
        self.assertEqual((cell.value, cell.data_type), ('=1+2', 'f'))

    def test_no_merge_returns_original_bytes(self):
        source = self.workbook('=1+2', 's', merge=False)
        self.assertIs(fill_merged_cells_xlsx(source), source)


if __name__ == '__main__':
    unittest.main()
