import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from docreader.parser.web_parser import StdWebParser


class WebRelativeURLTests(unittest.TestCase):
    def parse(self, head="", page_url=""):
        html = (
            '<html><head><title>Service manual</title>' + head + '</head><body><article>'
            '<h1>Service manual</h1><p>'
            + 'Check the deployment status and review the chart before restarting the service. ' * 10
            + '<a href="../reference.html">Troubleshooting reference</a> describes the recovery steps.</p>'
            '<figure><img src="images/chart.png" alt="Deployment chart"></figure>'
            '</article></body></html>'
        )
        result = SimpleNamespace(html=html, visible_text="", page_title="Service manual",
                                 http_status=None, error="", page_url=page_url)
        with patch.object(StdWebParser, "scrape", new=AsyncMock(return_value=result)):
            return StdWebParser(title="").parse_into_text(b"https://example.test/start/manual.html")

    def test_relative_links_use_the_imported_page_url(self):
        document = self.parse()
        self.assertIn("https://example.test/start/images/chart.png", document.content)
        self.assertIn("https://example.test/reference.html", document.content)

    def test_redirected_page_and_html_base_select_the_actual_asset_directory(self):
        document = self.parse('<base href="../assets/">',
                              "https://docs.example.test/releases/v2/manual.html")
        self.assertIn("https://docs.example.test/releases/assets/images/chart.png", document.content)
        self.assertIn("https://docs.example.test/releases/reference.html", document.content)

    def test_protocol_relative_base_keeps_the_final_page_scheme(self):
        document = self.parse('<base href="//cdn.example.test/docs/">',
                              "https://example.test/current/manual.html")
        self.assertIn("https://cdn.example.test/docs/images/chart.png", document.content)
        self.assertIn("https://cdn.example.test/reference.html", document.content)

    def test_only_the_first_base_href_is_used(self):
        document = self.parse('<base href="/assets/"><base href="https://ignored.example.test/">')
        self.assertIn("https://example.test/assets/images/chart.png", document.content)
        self.assertNotIn("ignored.example.test", document.content)

    def test_an_invalid_base_keeps_the_page_url(self):
        document = self.parse('<base href="https://[invalid/">')
        self.assertIn("https://example.test/start/images/chart.png", document.content)


if __name__ == "__main__":
    unittest.main()
