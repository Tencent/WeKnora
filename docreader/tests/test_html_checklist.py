import unittest
from docreader.parser.html_parser import HTMLParser

class HTMLChecklistTest(unittest.TestCase):
    def test_checked_and_unchecked_tasks_remain_distinct(self):
        doc = HTMLParser(file_name='checklist.html', file_type='html').parse_into_text(
            b'<ul><li><input type="checkbox" checked disabled>Backup verified</li>'
            b'<li><input type="checkbox" disabled>Deploy release</li></ul>'
        )
        self.assertIn('* [x] Backup verified', doc.content)
        self.assertIn('* [ ] Deploy release', doc.content)

    def test_ordinary_list_and_hidden_inputs_are_not_tasks(self):
        doc = HTMLParser(file_name='list.html', file_type='html').parse_into_text(
            b'<ul><li><input type="hidden" value="secret">Plain item</li></ul>'
        )
        self.assertEqual(doc.content, '* Plain item')
