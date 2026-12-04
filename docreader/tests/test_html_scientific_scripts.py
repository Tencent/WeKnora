import unittest
from docreader.parser.html_parser import HTMLParser

class HTMLScientificScriptsTest(unittest.TestCase):
    def test_chemical_and_mathematical_notation(self):
        doc = HTMLParser(file_name='formula.html', file_type='html').parse_into_text(
            b'<p>Water: H<sub>2</sub>O; area: x<sup>2</sup>; ion: Ca<sup>2+</sup>.</p>'
        )
        self.assertIn('H<sub>2</sub>O', doc.content)
        self.assertIn('x<sup>2</sup>', doc.content)
        self.assertIn('Ca<sup>2+</sup>', doc.content)

    def test_code_with_literal_tags_is_not_promoted(self):
        doc = HTMLParser(file_name='formula.html', file_type='html').parse_into_text(
            b'<pre>&lt;sup&gt;2&lt;/sup&gt;</pre>'
        )
        self.assertIn('```', doc.content)
        self.assertIn('<sup>2</sup>', doc.content)
