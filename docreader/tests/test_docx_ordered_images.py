"""Regression tests: DocxParser must keep extracted paragraph image links in ordered_text."""

import io
import unittest
from concurrent.futures import ThreadPoolExecutor
from unittest.mock import patch

from docx import Document as WordDocument
from docx.oxml import parse_xml
from docx.oxml.ns import nsdecls
from PIL import Image

from docreader.parser.docx_parser import Docx, DocxParser


class _FakeManager:
    def __enter__(self):
        self._items = []
        return self

    def __exit__(self, *exc):
        return False

    def list(self):
        return self._items


def _parse(content):
    with patch("docreader.parser.docx_parser.Manager", _FakeManager), patch(
        "docreader.parser.docx_parser.ProcessPoolExecutor", ThreadPoolExecutor
    ):
        return DocxParser(max_pages=100).parse_into_text(content)


def _docx_bytes(build):
    doc = WordDocument()
    build(doc)
    buf = io.BytesIO()
    doc.save(buf)
    return buf.getvalue()


def _png_bytes(width=80, height=80, color="red"):
    buf = io.BytesIO()
    Image.new("RGB", (width, height), color).save(buf, format="PNG")
    return buf.getvalue()


def _xml(fragment):
    head, rest = fragment.split(">", 1)
    return parse_xml(f"{head} {nsdecls('w')}>{rest}")


def _insert_before_sectpr(doc, element):
    body = doc.element.body
    body.insert(len(body) - 1, element)


class DocxOrderedImageTest(unittest.TestCase):
    """Images extracted from paragraphs must stay referenced in ordered_text."""

    def test_interleaved_images_remain_in_body_order_with_tables(self):
        first_png = _png_bytes(color="red")
        second_png = _png_bytes(color="blue")

        def build(doc):
            doc.add_paragraph("Before image")
            doc.add_paragraph().add_run().add_picture(io.BytesIO(first_png))
            table = doc.add_table(rows=1, cols=1)
            table.cell(0, 0).text = "Cell"
            caption = doc.add_paragraph("Caption ")
            caption.add_run().add_picture(io.BytesIO(second_png))
            doc.add_paragraph("After image")

        document = _parse(_docx_bytes(build))
        refs = list(document.images.keys())
        self.assertEqual(len(refs), 2)
        positions = [
            document.content.index("Before image"),
            document.content.index(f"![]({refs[0]})"),
            document.content.index("| Cell |"),
            document.content.index("Caption"),
            document.content.index(f"![]({refs[1]})"),
            document.content.index("After image"),
        ]
        self.assertEqual(positions, sorted(positions))

    def test_image_before_content_control_does_not_shift_later_image(self):
        first_png = _png_bytes(color="green")
        second_png = _png_bytes(color="yellow")

        def build(doc):
            doc.add_paragraph().add_run().add_picture(io.BytesIO(first_png))
            _insert_before_sectpr(
                doc,
                _xml(
                    "<w:sdt><w:sdtContent>"
                    "<w:p><w:r><w:t>Inside control</w:t></w:r></w:p>"
                    "</w:sdtContent></w:sdt>"
                ),
            )
            doc.add_paragraph().add_run().add_picture(io.BytesIO(second_png))

        document = _parse(_docx_bytes(build))
        refs = list(document.images.keys())
        self.assertEqual(len(refs), 2)
        positions = [
            document.content.index(f"![]({refs[0]})"),
            document.content.index("Inside control"),
            document.content.index(f"![]({refs[1]})"),
        ]
        self.assertEqual(positions, sorted(positions))

    def test_failed_image_upload_omits_broken_markdown_link(self):
        def build(doc):
            doc.add_paragraph("Before")
            doc.add_paragraph().add_run().add_picture(io.BytesIO(_png_bytes()))
            doc.add_paragraph("After")

        uploads = []

        def fail_upload(path):
            uploads.append(path)
            return ""

        with patch("docreader.parser.docx_parser.Manager", _FakeManager), patch(
            "docreader.parser.docx_parser.ProcessPoolExecutor", ThreadPoolExecutor
        ):
            _, ordered_text = Docx(
                enable_multimodal=True,
                upload_file=fail_upload,
            )(binary=_docx_bytes(build), max_workers=1, to_page=100)

        self.assertEqual(len(uploads), 1)
        self.assertEqual(ordered_text, "Before\n\nAfter")
        self.assertNotIn("![](", ordered_text)

    def test_image_only_document_still_emits_image_link(self):
        def build(doc):
            doc.add_paragraph().add_run().add_picture(io.BytesIO(_png_bytes()))

        document = _parse(_docx_bytes(build))
        refs = list(document.images.keys())
        self.assertEqual(len(refs), 1)
        self.assertEqual(document.content, f"![]({refs[0]})")


if __name__ == "__main__":
    unittest.main()
