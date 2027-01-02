"""Keep PPTX table cell boundaries intact in MarkItDown's Markdown tables."""

from markitdown.converters import PptxConverter
from pptx.chart.plot import BubblePlot, XyPlot
from pptx.oxml.ns import qn

from docreader.parser.csv_converter import _escape_cell


def _point_chart_markdown(chart, plot):
    # Scatter and bubble series have independent X coordinates rather than
    # a shared category axis. Missing cache entries must not shift later points.
    fields = ["xVal", "yVal"]
    header = ["Series", "X", "Y"]
    if isinstance(plot, BubblePlot):
        fields.append("bubbleSize")
        header.append("Size")
    rows = []
    for series in plot.series:
        points = {}
        for col, field in enumerate(fields):
            caches = series._element.xpath(
                f"./c:{field}/c:numRef/c:numCache/c:pt | ./c:{field}/c:numLit/c:pt"
            )
            for pt in caches:
                index = int(pt.get("idx"))
                values = points.setdefault(index, [""] * len(fields))
                values[col] = _escape_cell(pt.findtext(qn("c:v"), ""))
        label = _escape_cell(series.name)
        for index in sorted(points):
            rows.append("| " + " | ".join([label, *points[index]]) + " |")
    if not rows:
        return None
    title = f": {chart.chart_title.text_frame.text}" if chart.has_title else ""
    return "\n".join(
        [
            f"\n\n### Chart{title}\n",
            "| " + " | ".join(header) + " |",
            "| " + " | ".join(["---"] * len(header)) + " |",
            *rows,
        ]
    )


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
        try:
            if len(chart.plots) == 1 and isinstance(
                chart.plots[0], (XyPlot, BubblePlot)
            ):
                points = _point_chart_markdown(chart, chart.plots[0])
                if points:
                    return points
        except (AttributeError, IndexError, NotImplementedError, TypeError, ValueError):
            # Keep the existing conversion path for unsupported or empty plots.
            pass
        return super()._convert_chart_to_markdown(chart)
