"""Keep PPTX table cell boundaries intact in MarkItDown's Markdown tables."""

from markitdown.converters import PptxConverter
from pptx.oxml.ns import qn

from docreader.parser.csv_converter import _escape_cell


class EscapedPptxConverter(PptxConverter):
    def _convert_table_to_markdown(self, table, **kwargs):
        # MarkItDown writes cells through an HTML table and leaves "|" as it
        # is, so a cell holding one is read as two columns.
        rows = [[_escape_cell(cell.text) for cell in row.cells] for row in table.rows]
        if not rows:
            return "\n"
        lines = ["| " + " | ".join(row) + " |" for row in rows]
        lines.insert(1, "| " + " | ".join(["---"] * len(rows[0])) + " |")
        return "\n".join(lines) + "\n"

    def _convert_chart_to_markdown(self, chart):
        rendered = super()._convert_chart_to_markdown(chart)
        if rendered is not None:
            return rendered

        # python-pptx casts every cached value in a series to float. A single
        # Excel error (e.g. #N/A) makes MarkItDown fall through without text.
        # Recover the original values by point index so gaps stay aligned.
        unsupported = "\n\n[unsupported chart]\n\n"
        try:
            if not chart.plots:
                return unsupported
            categories = chart.plots[0].categories
            if not categories or not chart.series:
                return unsupported
            header = ["Category"]
            columns = []
            for series in chart.series:
                val_nodes = series._element.xpath("./c:val")
                if not val_nodes:
                    return unsupported
                header.append(_escape_cell(series.name))
                points = val_nodes[0].xpath(".//c:pt")
                columns.append(
                    {
                        int(pt.get("idx")): _escape_cell(pt.findtext(qn("c:v"), ""))
                        for pt in points
                    }
                )
            title = f": {chart.chart_title.text_frame.text}" if chart.has_title else ""
            lines = [f"\n\n### Chart{title}\n", "| " + " | ".join(header) + " |"]
            lines.append("| " + " | ".join(["---"] * len(header)) + " |")
            for idx, category in enumerate(categories):
                row = [_escape_cell(str(category.label))] + [
                    col.get(idx, "") for col in columns
                ]
                lines.append("| " + " | ".join(row) + " |")
            return "\n".join(lines)
        except (AttributeError, IndexError, TypeError, ValueError):
            return unsupported
