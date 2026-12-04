"""Native unary PDF contracts: release raw pages without changing the response."""

import base64
import hashlib
import io
import unittest
import weakref
from unittest.mock import patch

from PIL import Image

from docreader.parser import pdf_parser


class RawJPEG(bytearray):
    """A weak-referenceable real JPEG buffer; no ownership instrumentation in production."""


class PDFRawImageLifetimeTest(unittest.TestCase):
    def _check_route(self, force_scanned):
        buffer = io.BytesIO()
        pages = [Image.new("RGB", (64, 64), color) for color in ("white", "black", "red")]
        try:
            pages[0].save(buffer, format="PDF", save_all=True, append_images=pages[1:])
        finally:
            for page in pages:
                page.close()

        references, expected, released_before_next = [], [], []
        render = pdf_parser._render_scanned_pages
        encode = base64.b64encode

        def tracked_render(*args, **kwargs):
            result = render(*args, **kwargs)
            self.assertEqual(sorted(result), [0, 1, 2])
            tracked = {}
            for index in sorted(result):
                raw = RawJPEG(result.pop(index))
                expected.append(hashlib.sha256(raw).hexdigest())
                references.append(weakref.ref(raw))
                tracked[index] = raw
            return tracked

        def tracked_encode(raw):
            if released_before_next:
                released_before_next.append(references[len(released_before_next) - 1]() is None)
            else:
                released_before_next.append(True)
            return encode(raw)

        # Plain replacements avoid Mock.call_args_list retaining the raw buffers.
        with patch.object(pdf_parser, "_render_scanned_pages", new=tracked_render), \
                patch.object(pdf_parser.base64, "b64encode", new=tracked_encode):
            document = pdf_parser.PDFParser(
                file_name="lifetime.pdf", file_type="pdf", pdf_force_scanned=force_scanned,
            ).parse_into_text(buffer.getvalue())

        names = [f"images/lifetime_page_{index}.jpg" for index in range(1, 4)]
        self.assertEqual(list(document.images), names)
        self.assertEqual(
            [hashlib.sha256(base64.b64decode(document.images[name])).hexdigest() for name in names],
            expected,
        )
        self.assertEqual(document.metadata["page_count"], 3)
        self.assertEqual(document.metadata["scanned_page_count"], 3)
        self.assertEqual([block["locator"]["page"] for block in document.source_blocks], [1, 2, 3])
        self.assertTrue(all(name in document.content for name in names))
        self.assertEqual(released_before_next, [True, True, True],
                         "previous raw JPEG remains live while the next page is encoded")
        self.assertTrue(all(reference() is None for reference in references))

    def test_automatic_scanned_route_releases_previous_page(self):
        self._check_route(False)

    def test_forced_scanned_route_releases_previous_page(self):
        self._check_route(True)


if __name__ == "__main__":
    unittest.main()
