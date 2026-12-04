"""Identical public contracts run on the pre-lazy baseline and candidate."""

import io
import unittest
from dataclasses import replace
from unittest.mock import patch

from PIL import Image

from docreader.main import DocReaderServicer
from docreader.parser import pdf_parser
from docreader.proto.docreader_pb2 import ReadConfig, ReadRequest


def image_only_pdf():
    buffer = io.BytesIO()
    with Image.new("RGB", (64, 64), "white") as first, Image.new("RGB", (64, 64), "black") as second:
        first.save(buffer, format="PDF", save_all=True, append_images=[second])
    return buffer.getvalue()


class PDFLazyStreamContractTest(unittest.TestCase):
    def _check(self, force_scanned):
        config = ReadConfig()
        config.parser_engine_overrides["pdf_force_scanned"] = str(force_scanned).lower()
        request = ReadRequest(file_name="lazy.pdf", file_type="pdf", file_content=image_only_pdf(), config=config)
        service = DocReaderServicer()
        with patch.object(pdf_parser, "CONFIG", replace(pdf_parser.CONFIG, pdf_render_parallelism=1)), \
                patch.object(pdf_parser, "_render_page_to_jpeg", wraps=pdf_parser._render_page_to_jpeg) as render:
            stream = service.ReadStream(request, None)
            try:
                meta = next(stream).meta
                self.assertFalse(meta.error)
                self.assertEqual(meta.image_count, 2)
                self.assertEqual(render.call_count, 0, "metadata must precede scanned-page rendering")
                images = [frame.image for frame in stream]
                self.assertEqual(render.call_count, 2)
                self.assertEqual([image.filename for image in images], ["lazy_page_1.jpg", "lazy_page_2.jpg"])
                self.assertTrue(all(image.image_data.startswith(b"\xff\xd8") for image in images))
                self.assertEqual(len(meta.source_blocks), 2)
                self.assertIn("images/lazy_page_1.jpg", meta.markdown_content)
                self.assertIn("images/lazy_page_2.jpg", meta.markdown_content)
            finally:
                stream.close()

    def test_automatic_stream_metadata_precedes_rendering(self):
        self._check(False)

    def test_forced_stream_metadata_precedes_rendering(self):
        self._check(True)

    def test_unary_images_remain_materialized(self):
        with patch.object(pdf_parser, "CONFIG", replace(pdf_parser.CONFIG, pdf_render_parallelism=1)):
            result = pdf_parser.PDFParser(file_name="unary.pdf", file_type="pdf").parse_into_text(image_only_pdf())
        self.assertEqual(list(result.images), ["images/unary_page_1.jpg", "images/unary_page_2.jpg"])
        self.assertEqual(result.metadata["page_count"], 2)


if __name__ == "__main__":
    unittest.main()
