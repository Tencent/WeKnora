import io
import unittest

from docx import Document
from docx.oxml import OxmlElement
from docx.oxml.ns import qn

from docreader.tests.test_docx_tables import _parse, table_to_gfm_markdown


class DocxStructureTest(unittest.TestCase):
    def test_registered_docx_route_keeps_nested_table_text(self):
        from docreader.parser.registry import BUILTIN_ENGINE, registry

        doc = Document()
        cell = doc.add_table(rows=1, cols=1).cell(0, 0)
        cell.text = "before nested table"
        nested = cell.add_table(rows=1, cols=2)
        nested.cell(0, 0).text = "nested left field"
        nested.cell(0, 1).text = "nested right field"
        cell.add_paragraph("after nested table")
        stream = io.BytesIO()
        doc.save(stream)
        parser = registry.get_parser_class(BUILTIN_ENGINE, "docx")(
            file_name="nested.docx", file_type="docx"
        )
        parsed = parser.parse(stream.getvalue())
        for value in ("before nested table", "nested left field", "nested right field", "after nested table"):
            self.assertIn(value, parsed.content)
        self.assertLess(parsed.content.index("before nested table"), parsed.content.index("nested left field"))
        self.assertLess(parsed.content.index("nested right field"), parsed.content.index("after nested table"))

    def test_nested_tables_and_surrounding_paragraphs_keep_document_order(self):
        doc = Document()
        cell = doc.add_table(rows=1, cols=1).cell(0, 0)
        cell.text = "before"
        nested = cell.add_table(rows=1, cols=2)
        nested.cell(0, 0).text = "nested | value"
        nested.cell(0, 1).text = "nested second"
        cell.add_paragraph("after")
        stream = io.BytesIO()
        doc.save(stream)
        parsed = _parse(stream.getvalue())
        text = parsed.content
        self.assertIn("nested \\| value", text)
        self.assertIn("nested second", text)
        self.assertLess(text.index("before"), text.index("nested"))
        self.assertLess(text.index("nested"), text.index("after"))

    def test_omitted_leading_cell_preserves_column_alignment(self):
        table = Document().add_table(rows=2, cols=3)
        for cell, label in zip(table.rows[0].cells, ["A", "B", "C"]):
            cell.text = label
        table.cell(1, 1).text = "B value"
        table.cell(1, 2).text = "C value"
        row = table.rows[1]._tr
        row.remove(row.tc_lst[0])
        before = OxmlElement("w:gridBefore")
        before.set(qn("w:val"), "1")
        row.get_or_add_trPr().append(before)
        self.assertIn("|  | B value | C value |", table_to_gfm_markdown(table))


if __name__ == "__main__":
    unittest.main()
