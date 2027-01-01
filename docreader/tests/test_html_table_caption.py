import unittest
from email.message import EmailMessage
from dataclasses import replace
from unittest.mock import patch
from docreader.config import CONFIG
from docreader.parser.html_parser import HTMLToMarkdownParser
from docreader.parser.mhtml_parser import MHTMLParser

HTML = ('<table><caption><strong>2026 Revenue</strong> (USD)</caption>'
        '<tr><th>Area</th><th>Amount</th></tr><tr><td>North</td><td>5</td></tr></table>')


class CaptionTableTests(unittest.TestCase):
    def check_table(self, content):
        self.assertIn('**2026 Revenue** (USD)', content)
        self.assertIn('| Area | Amount |\n| --- | --- |\n| North | 5 |', content)
        self.assertLess(content.index('2026 Revenue'), content.index('| Area'))

    def test_html_conversion_keeps_caption_and_header(self):
        self.check_table(MHTMLParser().html_to_markdown(HTML))

    def test_uploaded_html_keeps_caption_and_header(self):
        with patch("docreader.parser.html_parser.CONFIG", replace(CONFIG, html_main_content=False)):
            document = HTMLToMarkdownParser(file_name="report.html").parse_into_text(HTML.encode())
        self.check_table(document.content)

    def test_web_archive_keeps_caption_and_header(self):
        archive = EmailMessage()
        archive.set_content('<html><body>' + HTML + '</body></html>', subtype='html')
        self.check_table(MHTMLParser(file_name='report.mhtml').parse_into_text(archive.as_bytes()).content)

    def test_tables_without_captions_keep_their_header(self):
        html = HTML.replace('<caption><strong>2026 Revenue</strong> (USD)</caption>', '')
        self.assertIn('| Area | Amount |\n| --- | --- |', MHTMLParser().html_to_markdown(html))


if __name__ == '__main__':
    unittest.main()
