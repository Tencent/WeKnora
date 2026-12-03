"""Responsive images remain available when an HTML file is imported."""

import unittest

from docreader.parser.html_parser import HTMLParser
from docreader.parser.mhtml_parser import MHTMLParser


class HTMLResponsiveImageTest(unittest.TestCase):
    def test_srcset_only_image_survives_the_html_pipeline(self):
        result = HTMLParser(file_name="article.html", file_type="html").parse_into_text(
            b'<p>Installation diagram</p><img alt="Wiring" '
            b'srcset="https://example.com/wiring.png 1x, '
            b'https://example.com/wiring@2x.png 2x">'
        )
        self.assertIn("![Wiring](https://example.com/wiring.png)", result.content)

    def test_existing_src_remains_authoritative(self):
        result = MHTMLParser().html_to_markdown(
            '<img src="fallback.png" srcset="retina.png 2x" alt="Wiring">'
        )
        self.assertEqual(result, "![Wiring](fallback.png)")

    def test_srcset_url_with_commas_is_not_truncated(self):
        result = MHTMLParser().html_to_markdown(
            '<img srcset="https://example.com/resize,w_640/diagram.png 640w, '
            'https://example.com/large.png 1280w" alt="Wiring">'
        )
        self.assertEqual(
            result, "![Wiring](https://example.com/resize,w_640/diagram.png)"
        )

    def test_srcset_candidate_is_resolved_through_archive_aliases(self):
        result = MHTMLParser().html_to_markdown(
            '<img srcset="diagram.png 1x, diagram@2x.png 2x" alt="Wiring">',
            image_aliases={"https://example.com/article/diagram.png": "images/diagram.png"},
            base_location="https://example.com/article/index.html",
        )
        self.assertEqual(result, "![Wiring](images/diagram.png)")

    def test_descriptorless_candidate_discards_the_separator(self):
        result = MHTMLParser().html_to_markdown(
            '<img srcset="small.png, large.png 2x" alt="Wiring">'
        )
        self.assertEqual(result, "![Wiring](small.png)")
