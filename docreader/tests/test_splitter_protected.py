import unittest

from docreader.splitter.splitter import TextSplitter


class ProtectedSplitTest(unittest.TestCase):
    def test_link_that_exactly_fits_stays_intact(self):
        link = "[guide](https://example.org/guide)"
        splitter = TextSplitter(chunk_size=len(link), chunk_overlap=0)

        chunks = splitter.split_text("See " + link + " for details")

        self.assertIn((4, 4 + len(link), link), chunks)

    def test_oversized_formula_respects_the_configured_byte_budget(self):
        text = "a$$中文$$b"
        splitter = TextSplitter(
            chunk_size=9, chunk_overlap=0, length_function=lambda s: len(s.encode())
        )

        chunks = splitter.split_text(text)

        self.assertEqual("".join(chunk for _, _, chunk in chunks), text)
        for start, end, chunk in chunks:
            self.assertLessEqual(len(chunk.encode()), 9)
            self.assertEqual(text[start:end], chunk)
