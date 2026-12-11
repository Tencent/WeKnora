"""Base64 image examples inside HTML ``<pre>`` blocks must stay literal."""

import unittest

from docreader.parser.markdown_parser import MarkdownImageUtil
from docreader.parser.parser import Parser

PNG_B64 = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4"
    "z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
)
IMAGE = f"![example](data:image/png;base64,{PNG_B64})"
REAL_IMAGE = f"![real](data:image/png;base64,{PNG_B64})"


class MarkdownHtmlPreImageTests(unittest.TestCase):
    def parse(self, text):
        return Parser().parse_file("example.md", "md", text.encode(), "builtin")

    def test_pre_examples_are_not_extracted(self):
        for block in (
            f"<pre><code>\n{IMAGE}\n</code></pre>",
            f'<PRE class="example">{IMAGE}</PRE>',
            f'<pre class="example">\n{IMAGE}\n</pre>',
            f"<pre>\n{IMAGE}\n</pre>",
        ):
            with self.subTest(block=block):
                doc = self.parse(block)
                self.assertEqual(doc.content, block)
                self.assertEqual(doc.images, {})

    def test_only_real_image_after_pre_is_extracted(self):
        block = f"<pre><code>\n{IMAGE}\n</code></pre>"
        doc = self.parse(f"{block}\n\n{REAL_IMAGE}")
        self.assertIn(block, doc.content)
        self.assertEqual(len(doc.images), 1)
        path, payload = next(iter(doc.images.items()))
        self.assertEqual(doc.content, f"{block}\n\n![real]({path})")
        self.assertEqual(payload, PNG_B64)

    def test_real_images_before_and_after_pre_are_extracted(self):
        block = f"<pre>\n{IMAGE}\n</pre>"
        doc = self.parse(f"{REAL_IMAGE}\n\n{block}\n\n{REAL_IMAGE}")
        self.assertIn(block, doc.content)
        self.assertEqual(len(doc.images), 2)
        for path, payload in doc.images.items():
            self.assertIn(f"![real]({path})", doc.content)
            self.assertEqual(payload, PNG_B64)

    def test_unclosed_pre_preserves_the_rest_of_the_document(self):
        raw = f"<pre>\n{IMAGE}\n"
        self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))


if __name__ == "__main__":
    unittest.main()
