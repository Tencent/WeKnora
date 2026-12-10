import csv
import io
import unittest

from openpyxl import Workbook

from docreader.parser.excel_parser import ExcelParser, _render_fields, _split_semantic_excel_row


class ExcelFieldBoundariesTest(unittest.TestCase):
    def test_csv_roundtrip(self):
        values = ['a,b', 'a"b', 'a\nb', 'a\rb', 'a\r\nb', '中文 ☃ ①', 'normal']
        fields = [(f'字段{i}', value) for i, value in enumerate(values)]
        rendered = _render_fields(fields)
        self.assertEqual(next(csv.reader(io.StringIO(rendered, newline=''))),
                         [f'{key}: {value}' for key, value in fields])

    def test_long_rows_keep_complete_fields_and_context(self):
        fields = [('id', 'record-1')] + [(f'字段{i}', ('中文,"\r\n' * 8)) for i in range(30)]
        chunks = _split_semantic_excel_row(fields, max_chars=256, context_column_count=1,
                                         sheet_name='明细', row_number=42)
        self.assertGreater(len(chunks), 1)
        actual = []
        for chunk in chunks:
            cells = next(csv.reader(io.StringIO(chunk, newline='')))
            self.assertEqual(cells[0], 'id: record-1')
            actual.extend(cells[1:])
        self.assertEqual(actual, [f'{key}: {value}' for key, value in fields[1:]])

    def test_newline_in_cell_keeps_original_source_row(self):
        wb = Workbook()
        ws = wb.active
        ws.title = '明细'
        ws.append(['编号', '描述'])
        for i in range(1, 120):
            ws.append([i, 'a,b\n中文"引号"\r结束'])
        stream = io.BytesIO()
        wb.save(stream)
        doc = ExcelParser(file_name='test.xlsx', file_type='xlsx').parse_into_text(stream.getvalue())
        self.assertTrue(doc.source_blocks)
        rows = [b['locator']['row_start'] for b in doc.source_blocks]
        self.assertEqual(sorted(set(rows)), list(range(2, 121)))
        for block in doc.source_blocks:
            self.assertEqual(block['locator']['mapping'], 'exact')
            self.assertTrue(doc.content[block['start']:block['end']])


if __name__ == '__main__':
    unittest.main()
