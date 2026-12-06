"""Exercise original-source preservation through the real builtin registry."""

import unittest

from docreader.parser.parser import Parser


class MarkdownOriginalDispatchTest(unittest.TestCase):
    def setUp(self):
        self.raw = (
            "\ufeff# Original\r\n\r\n|ID|Rate|\r\n|---|---|\r\n"
            "|00123|12.50%|\r\n\r\n`NTOS_01::read();`\r\n"
        )

    def test_unary_builtin_preserves_original_markdown(self):
        document = Parser().parse_file(
            "original.md", "md", self.raw.encode(), parser_engine="builtin"
        )
        self.assertEqual(document.content, self.raw)
        self.assertEqual(document.images, {})

    def test_stream_builtin_preserves_original_markdown(self):
        stream = Parser().parse_file_stream(
            "original.md", "md", self.raw.encode(), parser_engine="builtin"
        )
        self.assertEqual(stream.document.content, self.raw)
        self.assertEqual(stream.image_count, 0)


if __name__ == "__main__":
    unittest.main()
