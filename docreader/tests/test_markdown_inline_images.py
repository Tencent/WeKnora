"""Literal Markdown examples must not become extracted image resources."""

import base64
import unittest

from docreader.parser.markdown_parser import MarkdownImageUtil
from docreader.parser.parser import Parser

PNG_B64 = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4"
    "z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
)
IMAGE = f"![example](data:image/png;base64,{PNG_B64})"


class MarkdownInlineImageTests(unittest.TestCase):
    def parse(self, text):
        return Parser().parse_file("example.md", "md", text.encode())

    def test_indented_code_preserves_literal_images(self):
        real = IMAGE.replace("[example]", "[real]")
        cases = (
            ("four spaces", "", f"    {IMAGE}", ""),
            ("tab", "", f"\t{IMAGE}", ""),
            ("space and tab", "", f" \t{IMAGE}", ""),
            ("ordinary image", "", "", real),
            ("adjacent image", "", f"    {IMAGE}\n\n", real),
            ("code across blank lines", "", f"    {IMAGE}\n\n\t{IMAGE}\n", real),
            ("after a heading", "# Heading\n", f"    {IMAGE}\n", real),
            ("after a setext heading", "Heading\n===\n", f"    {IMAGE}\n", real),
            ("quoted code", "", f">     {IMAGE}\n", f"> {real}"),
            ("list code", "1.  Item\n\n", f"        {IMAGE}\n\n", f"    {real}"),
            ("list continuation", "1.  Item\n\n", "", f"    {real}"),
            ("list continuation after fence", "- Item\n  ~~~\n  ~~~\n", "", f"    {real}"),
            ("paragraph continuation", "Paragraph\n", "", f"    {real}"),
        )
        for label, prefix, code, image in cases:
            with self.subTest(case=label):
                raw = prefix + code + image
                doc = Parser().parse_file("example.md", "md", raw.encode(), "builtin")
                self.assertEqual(len(doc.images), int(bool(image)))
                if image:
                    path, payload = next(iter(doc.images.items()))
                    self.assertRegex(path, r"^images/[\w-]+\.png$")
                    self.assertEqual(payload, PNG_B64)
                    image = image.replace(real, f"![real]({path})")
                self.assertEqual(doc.content, prefix + code + image)

    def test_literal_examples_survive_public_file_parser(self):
        for code in (
            f"`{IMAGE}`",
            f"`` {IMAGE} ` literal ``",
            f"`first line\n{IMAGE}\nlast line`",
            "`![example](data:image/png;base64,a)`",
            f"`{IMAGE}\\`",
            f"\\``{IMAGE}`",
        ):
            with self.subTest(code=code):
                raw = f"Use {code} in your documentation.\n"
                doc = self.parse(raw)
                self.assertEqual(doc.content, raw)
                self.assertEqual(doc.images, {})

    def test_only_real_images_are_extracted(self):
        code = f"`{IMAGE}`"
        raw = f"{IMAGE} and {code} and {IMAGE}"
        doc = self.parse(raw)
        self.assertIn(code, doc.content)
        self.assertEqual(len(doc.images), 2)
        for path, payload in doc.images.items():
            self.assertIn(f"![example]({path})", doc.content)
            self.assertEqual(payload, PNG_B64)

    def test_preceding_image_does_not_supply_the_embedded_images_opener(self):
        literal = f"`{IMAGE}`"
        for preceding in ("![linked](logo.png)", "![reference][logo]"):
            with self.subTest(preceding=preceding):
                raw = f"{preceding} and {literal}"
                doc = self.parse(raw)
                self.assertEqual(doc.content, raw)
                self.assertEqual(doc.images, {})

                raw = f"\\{preceding} and {IMAGE}"
                doc = self.parse(raw)
                self.assertEqual(len(doc.images), 1)
                path, payload = next(iter(doc.images.items()))
                self.assertEqual(payload, PNG_B64)
                self.assertEqual(doc.content, f"\\{preceding} and ![example]({path})")

    def test_unmatched_and_escaped_openers_do_not_hide_images(self):
        for raw in (
            f"`{IMAGE}",
            f"``{IMAGE}`",
            f"\\`{IMAGE}`",
            f"`unmatched\n\n{IMAGE}\n\n`",
        ):
            with self.subTest(raw=raw):
                doc = self.parse(raw)
                self.assertEqual(len(doc.images), 1)

    def test_even_backslashes_still_allow_code(self):
        raw = f"\\\\`{IMAGE}`"
        doc = self.parse(raw)
        self.assertEqual(doc.content, raw)
        self.assertEqual(doc.images, {})

    def test_backticks_do_not_pair_across_block_boundaries(self):
        for raw in (
            f"> - literal `\n> - {IMAGE} `",
            f"literal `\n# Heading\n{IMAGE} `",
            f"# Heading `\n{IMAGE} `",
            f"literal `\n# {IMAGE} `",
        ):
            with self.subTest(raw=raw):
                doc = self.parse(raw)
                self.assertEqual(len(doc.images), 1)
                path, payload = next(iter(doc.images.items()))
                expected = raw.replace(IMAGE, f"![example]({path})")
                self.assertEqual(doc.content, expected)
                self.assertEqual(payload, PNG_B64)

    def test_ordered_marker_can_continue_inline_code_in_a_paragraph(self):
        raw = f"Example: `line one\n2. {IMAGE}`"
        doc = self.parse(raw)
        self.assertEqual(doc.content, raw)
        self.assertEqual(doc.images, {})

    def test_inline_code_within_heading_stays_literal(self):
        raw = f"# Example: `{IMAGE}`"
        doc = self.parse(raw)
        self.assertEqual(doc.content, raw)
        self.assertEqual(doc.images, {})

    def test_code_in_alt_text_does_not_hide_real_image(self):
        raw = IMAGE.replace("[example]", "[a `literal` example]")
        doc = self.parse(raw)
        self.assertEqual(len(doc.images), 1)
        path = next(iter(doc.images))
        self.assertEqual(doc.content, f"![a `literal` example]({path})")

    def test_replace_false_ignores_code_resources_too(self):
        raw = f"`{IMAGE}` and {IMAGE}"
        text, images = MarkdownImageUtil().extract_base64(raw, replace=False)
        self.assertEqual(text, raw)
        self.assertEqual(list(images.values()), [base64.b64decode(PNG_B64)])

    def test_inline_and_fenced_examples_together(self):
        raw = f"`{IMAGE}`\n\n```md\n{IMAGE}\n```\n\n{IMAGE}"
        doc = self.parse(raw)
        self.assertIn(f"`{IMAGE}`", doc.content)
        self.assertIn(f"```md\n{IMAGE}\n```", doc.content)
        self.assertEqual(len(doc.images), 1)

    def test_quoted_fences_preserve_examples_and_extract_following_image(self):
        for quote, fence, example in (
            ("> ", "```", f"# {IMAGE}"),
            ("> > ", "~~~", f"- {IMAGE}"),
            ("> ", "```", f"> ```\n> # {IMAGE}"),
        ):
            with self.subTest(quote=quote, fence=fence, example=example):
                code = f"{quote}{fence}md\n{quote}{example}\n{quote}{fence}\n"
                real_image = IMAGE.replace("[example]", "[real]")
                doc = self.parse(f"{code}{quote}{real_image}")
                self.assertEqual(len(doc.images), 1)
                path, payload = next(iter(doc.images.items()))
                self.assertEqual(doc.content, f"{code}{quote}![real]({path})")
                self.assertEqual(payload, PNG_B64)

    def test_unclosed_quoted_fence_ends_with_its_quote(self):
        code = f"> > ```md\n> > # {IMAGE}\n"
        real_image = IMAGE.replace("[example]", "[real]")
        doc = self.parse(f"{code}> {real_image}")
        self.assertEqual(len(doc.images), 1)
        path = next(iter(doc.images))
        self.assertEqual(doc.content, f"{code}> ![real]({path})")

    def test_escaped_marker_stays_literal(self):
        for backslashes in ("\\", "\\\\\\"):
            with self.subTest(backslashes=len(backslashes)):
                raw = f"{backslashes}{IMAGE}\n"
                doc = self.parse(raw)
                self.assertEqual(doc.content, raw)
                self.assertEqual(doc.images, {})

    def test_even_backslash_run_leaves_one_real_image(self):
        escaped = "\\" + IMAGE
        real = "\\\\" + IMAGE
        doc = self.parse(f"{escaped}\n\n{real}\n")
        self.assertEqual(len(doc.images), 1)
        path, payload = next(iter(doc.images.items()))
        self.assertEqual(
            doc.content, f"{escaped}\n\n" + "\\\\" + f"![example]({path})\n"
        )
        self.assertEqual(payload, PNG_B64)

    def test_helper_preserves_multiline_crlf_code(self):
        raw = f"`first\r\n{IMAGE}\r\nlast`\r\n"
        self.assertEqual(MarkdownImageUtil().extract_base64(raw), (raw, {}))


if __name__ == "__main__":
    unittest.main()
