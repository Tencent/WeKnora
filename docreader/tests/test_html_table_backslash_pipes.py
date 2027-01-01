import unittest
from docreader.parser.html_parser import HTMLParser

class HTMLTableBackslashPipeTest(unittest.TestCase):
    def test_backslash_before_pipe_keeps_text_in_its_cell(self):
        for count in (1, 2, 3):
            with self.subTest(count=count):
                value = 'path' + '\\' * count + '|option'
                html = '<table><tr><th>A</th><th>B</th></tr><tr><td>' + value + '</td><td>tail</td></tr></table>'
                doc = HTMLParser(file_name='commands.html', file_type='html').parse_into_text(html.encode())
                escaped = 'path' + '\\' * (count * 2 + 1) + '|option'
                self.assertIn('| ' + escaped + ' | tail |', doc.content)
