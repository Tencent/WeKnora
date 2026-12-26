import unittest
from io import BytesIO

from pptx import Presentation
from pptx.chart.data import CategoryChartData
from pptx.enum.chart import XL_CHART_TYPE
from pptx.oxml.ns import qn
from pptx.oxml.xmlchemy import OxmlElement
from pptx.util import Inches

from docreader.parser.parser import Parser


def _combo_deck(error="#N/A"):
    prs = Presentation()
    slide = prs.slides.add_slide(prs.slide_layouts[5])
    slide.shapes.title.text = "Sales vs Target"
    data = CategoryChartData()
    data.categories = ["Q1", "Q2", "Q3"]
    data.add_series("Actual", [100, 120, 140])
    data.add_series("Target", [110, 115, 130])
    chart = slide.shapes.add_chart(
        XL_CHART_TYPE.COLUMN_CLUSTERED, Inches(1), Inches(2), Inches(7), Inches(4), data
    ).chart
    chart.chart_title.text_frame.text = "Performance"
    # Move the second series into a lineChart plot to build a column + line combo chart.
    plot_area = chart._chartSpace.xpath(".//c:plotArea")[0]
    bar_chart = plot_area.find(qn("c:barChart"))
    target_ser = bar_chart.findall(qn("c:ser"))[1]
    bar_chart.remove(target_ser)
    line_chart = OxmlElement("c:lineChart")
    grouping = OxmlElement("c:grouping")
    grouping.set("val", "standard")
    line_chart.append(grouping)
    line_chart.append(target_ser)
    for ax_id in bar_chart.findall(qn("c:axId")):
        ax_copy = OxmlElement("c:axId")
        ax_copy.set("val", ax_id.get("val"))
        line_chart.append(ax_copy)
    plot_area.insert(list(plot_area).index(bar_chart) + 1, line_chart)
    if error:
        point = target_ser.xpath("./c:val//c:pt[@idx='1']")[0]
        point.find(qn("c:v")).text = error
    prs.slides.add_slide(prs.slide_layouts[5]).shapes.title.text = "Next steps"
    buf = BytesIO()
    prs.save(buf)
    return buf.getvalue()


def _deck(error=None):
    prs = Presentation()
    slide = prs.slides.add_slide(prs.slide_layouts[5])
    slide.shapes.title.text = "Weekly orders"
    data = CategoryChartData()
    data.categories = ["Monday", "Tuesday", "Wednesday"]
    data.add_series("Orders", [120, 100, 180])
    data.add_series("Returns", [1, None, 3])
    chart = slide.shapes.add_chart(
        XL_CHART_TYPE.LINE, Inches(1), Inches(2), Inches(7), Inches(4), data
    ).chart
    chart.chart_title.text_frame.text = "Volume"
    if error:
        # A formula like =NA() can leave an Excel error in the chart cache.
        point = chart.series[0]._element.xpath("./c:val//c:pt[@idx='1']")[0]
        point.find(qn("c:v")).text = error
    prs.slides.add_slide(prs.slide_layouts[5]).shapes.title.text = "Fulfillment plan"
    buf = BytesIO()
    prs.save(buf)
    return buf.getvalue()


class PPTXChartErrorTests(unittest.TestCase):
    def test_cached_error_keeps_chart_and_later_slides(self):
        for error in ("#N/A", "#DIV/0!"):
            with self.subTest(error=error):
                content = (
                    Parser().parse_file("orders.pptx", "pptx", _deck(error)).content
                )
                self.assertIn("# Weekly orders", content)
                self.assertIn("### Chart: Volume", content)
                self.assertIn("| Category | Orders | Returns |", content)
                self.assertIn("| Monday | 120 | 1 |", content)
                self.assertIn(f"| Tuesday | {error} |  |", content)
                self.assertIn("| Wednesday | 180 | 3 |", content)
                self.assertIn("# Fulfillment plan", content)

    def test_numeric_chart_keeps_default_rendering(self):
        content = Parser().parse_file("orders.pptx", "pptx", _deck()).content
        self.assertIn("| Monday | 120.0 | 1.0 |", content)
        self.assertIn("| Wednesday | 180.0 | 3.0 |", content)

    def test_combo_chart_with_cached_error_recovers_all_plots(self):
        content = Parser().parse_file("combo.pptx", "pptx", _combo_deck("#N/A")).content
        self.assertIn("# Sales vs Target", content)
        self.assertIn("### Chart: Performance", content)
        self.assertIn("| Category | Actual | Target |", content)
        self.assertIn("| Q1 | 100 | 110 |", content)
        self.assertIn("| Q2 | 120 | #N/A |", content)
        self.assertIn("| Q3 | 140 | 130 |", content)
        self.assertIn("# Next steps", content)
