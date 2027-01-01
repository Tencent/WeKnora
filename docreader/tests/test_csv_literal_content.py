import io
import unittest
from markitdown import StreamInfo
from docreader.parser.csv_converter import EscapedCSVConverter

class CSVLiteralContentTest(unittest.TestCase):
    def test_html_and_markdown_are_literal_field_values(self):
        data = 'Value\n<beta>\n&copy;\n*required*\n[label](https://example.com)\n`code`\n'
        result = EscapedCSVConverter().convert(io.BytesIO(data.encode()), StreamInfo(extension='.csv', charset='utf-8'))
        self.assertEqual(result.markdown, '| Value |\n| --- |\n| &lt;beta&gt; |\n| &amp;copy; |\n| \\*required\\* |\n| \\[label\\](https://example.com) |\n| \\`code\\` |')

    def test_pipe_backslash_and_multiline_cells_keep_existing_boundaries(self):
        result = EscapedCSVConverter().convert(io.BytesIO(b'A,B\nx,"C:\\folder\\|value"\ny,"line one\nline two"\n'), StreamInfo(extension='.csv', charset='utf-8'))
        self.assertIn('C:\\\\folder\\\\\\|value', result.markdown)
        self.assertIn('| y | line one<br />line two |', result.markdown)
