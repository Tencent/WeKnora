import unittest

from docreader.parser.markdown_parser import MarkdownImageUtil, MarkdownParser

PNG_B64 = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGOYECAE"
    "AAJmAPMaGrvdAAAAAElFTkSuQmCC"
)


class MarkdownImageParameterTests(unittest.TestCase):
    def test_data_uri_parameters_before_base64_still_extract(self):
        image = f"![logo](data:image/png;charset=utf-8;name=logo;base64,{PNG_B64})"

        text, images = MarkdownImageUtil().extract_base64(image, "images")

        self.assertEqual(len(images), 1)
        path, content = next(iter(images.items()))
        self.assertRegex(path, r"^images/[0-9a-f-]+\.png$")
        self.assertEqual(content[:8], b"\x89PNG\r\n\x1a\n")
        self.assertNotIn("data:image", text)
        self.assertIn(path, text)

        document = MarkdownParser().parse_into_text(image.encode())
        self.assertEqual(len(document.images), 1)
        self.assertNotIn("data:image", document.content)


if __name__ == "__main__":
    unittest.main()
