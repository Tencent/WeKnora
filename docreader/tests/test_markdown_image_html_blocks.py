"""Base64 image extraction must preserve literal examples in HTML raw-text blocks."""

import base64
import unittest

from docreader.parser.markdown_parser import MarkdownImageUtil, MarkdownParser

PNG_B64 = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGOYECAE"
    "AAJmAPMaGrvdAAAAAElFTkSuQmCC"
)
IMAGE = f"![probe](data:image/png;base64,{PNG_B64})"


class MarkdownImageHtmlBlockTest(unittest.TestCase):
    def test_pre_block_keeps_its_example_and_yields_no_image(self):
        raw = f"<pre><code>\n{IMAGE}\n</code></pre>\n"
        document = MarkdownParser(file_name="example.md").parse(raw.encode())
        self.assertEqual(document.content, raw)
        self.assertEqual(document.images, {})

    def test_pre_block_does_not_hide_a_real_image_after_it(self):
        example = f"<pre><code>\n{IMAGE}\n</code></pre>"
        raw = f"{example}\n\n{IMAGE}"
        document = MarkdownParser().parse(raw.encode())
        self.assertIn(example, document.content)
        self.assertEqual(len(document.images), 1)
        path, payload = next(iter(document.images.items()))
        self.assertIn(f"![probe]({path})", document.content)
        self.assertEqual(payload, PNG_B64)

    def test_single_line_raw_text_elements_are_literal(self):
        for tag in ("pre", "script", "style", "textarea"):
            raw = f"<{tag}>{IMAGE}</{tag}>\n"
            with self.subTest(tag=tag):
                self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))

    def test_text_after_the_closing_tag_is_markdown_again(self):
        raw = f"<pre>\n{IMAGE}\n</pre>\n\n{IMAGE}"
        text, images = MarkdownImageUtil().extract_base64(raw)
        self.assertEqual(len(images), 1)
        self.assertEqual(text.count(IMAGE), 1)

    def test_case_insensitive_tag_and_indented_block(self):
        for opening in ("<PRE>", "   <pre>", "<pre >"):
            raw = f"{opening}\n{IMAGE}\n</pre>\n"
            with self.subTest(opening=opening):
                self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))

    def test_nested_and_split_raw_blocks_do_not_hide_real_images(self):
        real = IMAGE.replace("![probe]", "![real]")
        cases = {
            "block quote": f"> <pre>\n> {IMAGE}\n\n{real}",
            "split tag": f'<pre\n  class="example">\n{IMAGE}\n</pre>\n\n{real}',
            "list marker": f"- <pre>\n  {IMAGE}\n  </pre>\n\n{real}",
            "split tag CRLF": f'<pre\r\n  class="example">\r\n{IMAGE}\r\n</pre>\r\n\r\n{real}',
        }
        for name, raw in cases.items():
            with self.subTest(case=name):
                text, images = MarkdownImageUtil().extract_base64(raw)
                self.assertIn(IMAGE, text)
                self.assertNotIn(real, text)
                self.assertEqual(len(images), 1)
                path, payload = next(iter(images.items()))
                self.assertIn(f"![real]({path})", text)
                self.assertEqual(payload, base64.b64decode(PNG_B64))


if __name__ == '__main__':
    unittest.main()
