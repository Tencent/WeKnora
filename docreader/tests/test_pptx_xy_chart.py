import unittest
from io import BytesIO

from pptx import Presentation
from pptx.chart.data import BubbleChartData, XyChartData
from pptx.enum.chart import XL_CHART_TYPE
from pptx.oxml.ns import qn
from pptx.util import Inches

from docreader.parser.parser import Parser


def _content(bubble=False, gap=False):
    prs = Presentation()
    slide = prs.slides.add_slide(prs.slide_layouts[5])
    slide.shapes.title.text = "Supplier comparison"
    data = BubbleChartData() if bubble else XyChartData()
    kind = XL_CHART_TYPE.BUBBLE if bubble else XL_CHART_TYPE.XY_SCATTER
    east = data.add_series("East | A")
    west = data.add_series("West")
    for x, y, size in [(0, 115, 210), (12, 80, 96), (16, 59, 7)]:
        if bubble:
            east.add_data_point(x, y, size)
        else:
            east.add_data_point(x, y)
    if bubble:
        west.add_data_point(8, 93, 160)
    else:
        west.add_data_point(8, 93)
    chart = slide.shapes.add_chart(
        kind, Inches(1), Inches(2), Inches(7), Inches(4), data
    ).chart
    chart.chart_title.text_frame.text = "Delivery days and cost"
    if gap:
        series = chart.series[0]._element
        point = series.xpath("./c:yVal//c:pt[@idx='1']")[0]
        point.getparent().remove(point)
        series.xpath("./c:xVal//c:pt[@idx='2']")[0].find(qn("c:v")).text = "#N/A"
    prs.slides.add_slide(prs.slide_layouts[5]).shapes.title.text = "Recommendation"
    buf = BytesIO()
    prs.save(buf)
    return Parser().parse_file("supplier.pptx", "pptx", buf.getvalue()).content


class PPTXPointChartTests(unittest.TestCase):
    def test_scatter_keeps_each_series_points_and_escapes_labels(self):
        content = _content()
        self.assertIn("### Chart: Delivery days and cost", content)
        self.assertIn(
            "| Series | X | Y |\n| --- | --- | --- |\n"
            "| East \\| A | 0 | 115 |\n| East \\| A | 12 | 80 |\n"
            "| East \\| A | 16 | 59 |\n| West | 8 | 93 |",
            content,
        )
        self.assertIn("# Recommendation", content)

    def test_bubble_aligns_sizes_with_sparse_and_error_points(self):
        content = _content(bubble=True, gap=True)
        self.assertIn("| Series | X | Y | Size |", content)
        self.assertIn(r"| East \| A | 0 | 115 | 210 |", content)
        self.assertIn(r"| East \| A | 12 |  | 96 |", content)
        self.assertIn(r"| East \| A | #N/A | 59 | 7 |", content)
        self.assertIn("| West | 8 | 93 | 160 |", content)
        self.assertIn("# Recommendation", content)
