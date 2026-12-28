"""Regression tests for _process_multiprocess_results with empty content_sequence."""

import importlib.util
import sys
import tempfile
import types
import unittest
from pathlib import Path
from unittest.mock import patch


@patch.dict(sys.modules)
def _load_docx_parser():
    """Load docx_parser without triggering docreader.parser.__init__ (textract)."""
    root = Path(__file__).resolve().parents[2]
    docreader_pkg = types.ModuleType("docreader")
    docreader_pkg.__path__ = [str(root / "docreader")]
    sys.modules.setdefault("docreader", docreader_pkg)
    parser_pkg = types.ModuleType("docreader.parser")
    parser_pkg.__path__ = [str(root / "docreader" / "parser")]
    sys.modules["docreader.parser"] = parser_pkg

    spec = importlib.util.spec_from_file_location(
        "docreader.parser.docx_parser",
        root / "docreader" / "parser" / "docx_parser.py",
    )
    module = importlib.util.module_from_spec(spec)
    sys.modules["docreader.parser.docx_parser"] = module
    spec.loader.exec_module(module)
    return module


docx_parser = _load_docx_parser()
Docx = docx_parser.Docx
ImageData = docx_parser.ImageData
LineData = docx_parser.LineData


def _make_image(directory, name="img.png"):
    path = Path(directory) / name
    path.write_bytes(b"fake-png-bytes")
    image = ImageData()
    image.local_path = str(path)
    return image


class DocxEmptySequenceTest(unittest.TestCase):
    def test_empty_content_sequence_after_image_line_is_preserved(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            image = _make_image(tmpdir)
            uploaded_url = "https://example.com/page1.png"
            processor = Docx(upload_file=lambda _path: uploaded_url)

            page1 = LineData(
                text="page 1 text",
                images=[image],
                extra_info="page-1-extra",
                page_num=1,
                content_sequence=[("text", "page 1 text"), ("image", image)],
            )
            page2 = LineData(
                text="page 2 text only",
                images=[],
                extra_info="page-2-extra",
                page_num=2,
                content_sequence=[],
            )

            processor._process_multiprocess_results([page1, page2])

            self.assertEqual([line.page_num for line in processor.all_lines], [1, 2])
            self.assertEqual(
                processor.all_lines[0].text, f"page 1 text\n\n![]({uploaded_url})"
            )
            self.assertEqual(processor.all_lines[0].extra_info, "page-1-extra")
            self.assertEqual(processor.all_lines[1].text, "page 2 text only")
            self.assertEqual(processor.all_lines[1].page_num, 2)
            self.assertEqual(processor.all_lines[1].extra_info, "page-2-extra")

    def test_empty_content_sequence_before_image_line_keeps_own_page_num(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            image = _make_image(tmpdir, name="page3.png")
            uploaded_url = "https://example.com/page3.png"
            processor = Docx(upload_file=lambda _path: uploaded_url)

            page0 = LineData(
                text="page 0 text only",
                images=[],
                extra_info="page-0-extra",
                page_num=0,
                content_sequence=[],
            )
            page3 = LineData(
                text="page 3 text",
                images=[image],
                extra_info="page-3-extra",
                page_num=3,
                content_sequence=[("text", "page 3 text"), ("image", image)],
            )

            processor._process_multiprocess_results([page0, page3])

            self.assertEqual([line.page_num for line in processor.all_lines], [0, 3])
            self.assertEqual(processor.all_lines[0].text, "page 0 text only")
            self.assertEqual(processor.all_lines[0].page_num, 0)
            self.assertEqual(processor.all_lines[0].extra_info, "page-0-extra")
            self.assertEqual(
                processor.all_lines[1].text, f"page 3 text\n\n![]({uploaded_url})"
            )
            self.assertEqual(processor.all_lines[1].extra_info, "page-3-extra")


if __name__ == "__main__":
    unittest.main()
