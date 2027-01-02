"""Keep PPTX table cell boundaries intact in MarkItDown's Markdown tables."""

from markitdown.converters import PptxConverter

from docreader.parser.csv_converter import _escape_cell


class EscapedPptxConverter(PptxConverter):
    def _convert_table_to_markdown(self, table, **kwargs):
        # MarkItDown writes cells through an HTML table and leaves "|" as it
        # is, so a cell holding one is read as two columns.
        # Markdown has no row/column spans. Repeat the label only in cells
        # covered by a PowerPoint merge, leaving ordinary blanks alone.
        rows = []
        merged = {}
        height, width = len(table.rows), len(table.columns)
        for r, row in enumerate(table.rows):
            cells = []
            for c, cell in enumerate(row.cells):
                if cell.is_spanned:
                    # Covered cells can retain text that the slide never shows.
                    cells.append(merged.get((r, c), ""))
                    continue
                text = _escape_cell(cell.text)
                cells.append(text)
                if cell.is_merge_origin:
                    for i in range(r, min(r + cell.span_height, height)):
                        for j in range(c, min(c + cell.span_width, width)):
                            merged[i, j] = text
            rows.append(cells)
        if not rows:
            return "\n"
        lines = ["| " + " | ".join(row) + " |" for row in rows]
        lines.insert(1, "| " + " | ".join(["---"] * len(rows[0])) + " |")
        return "\n".join(lines) + "\n"
