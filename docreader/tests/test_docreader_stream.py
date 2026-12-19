import io
import os
import unittest
from dataclasses import replace
from types import SimpleNamespace
from unittest.mock import patch

from PIL import Image

import docreader.parser.pdf_parser as pdf_parser
from docreader.main import DocReaderServicer
from docreader.proto.docreader_pb2 import ReadConfig, ReadRequest


def _scanned_pdf(page_count=2):
    buffer = io.BytesIO()
    pages = [Image.new("RGB", (64, 64), color) for color in ("white", "black")]
    sequence = (pages * ((page_count // len(pages)) + 1))[:page_count]
    sequence[0].save(
        buffer,
        format="PDF",
        save_all=True,
        append_images=sequence[1:],
    )
    return buffer.getvalue()


class _NoopPreprocessRunner:
    def __init__(self):
        self.limits = SimpleNamespace(max_workers=1)

    def run(self, *args, **kwargs):
        return None

    def close(self):
        pass


class ReadStreamPDFTest(unittest.TestCase):
    def test_metadata_precedes_lazy_scanned_page_rendering(self):
        config = ReadConfig()
        config.parser_engine_overrides["pdf_force_scanned"] = "true"
        request = ReadRequest(
            file_content=_scanned_pdf(2),
            file_name="scan.pdf",
            file_type="pdf",
            config=config,
        )
        service = DocReaderServicer(preprocess_runner=_NoopPreprocessRunner())
        real_render = pdf_parser._render_page_to_jpeg
        stream = None

        try:
            with patch.object(
                pdf_parser,
                "CONFIG",
                replace(pdf_parser.CONFIG, pdf_render_parallelism=1),
            ):
                with patch.object(
                    pdf_parser,
                    "_render_page_to_jpeg",
                    wraps=real_render,
                ) as render:
                    stream = service.ReadStream(request, None)
                    meta = next(stream).meta
                    self.assertEqual(meta.image_count, 2)
                    self.assertEqual(render.call_count, 0)

                    first = next(stream).image
                    self.assertEqual(first.filename, "scan_page_1.jpg")
                    self.assertTrue(first.image_data.startswith(b"\xff\xd8"))
                    self.assertEqual(render.call_count, 1)

                    second = next(stream).image
                    self.assertEqual(second.filename, "scan_page_2.jpg")
                    self.assertTrue(second.image_data.startswith(b"\xff\xd8"))
                    self.assertEqual(render.call_count, 2)

                    with self.assertRaises(StopIteration):
                        next(stream)
        finally:
            if stream is not None:
                stream.close()
            service.close()

    def test_cancelling_after_metadata_removes_temporary_pdf(self):
        config = ReadConfig()
        config.parser_engine_overrides["pdf_force_scanned"] = "true"
        request = ReadRequest(
            file_content=_scanned_pdf(2),
            file_name="scan.pdf",
            file_type="pdf",
            config=config,
        )
        service = DocReaderServicer(preprocess_runner=_NoopPreprocessRunner())
        real_write = pdf_parser._write_pdf_temp_file
        temp_paths = []
        stream = None

        def record_temp_path(content):
            path = real_write(content)
            temp_paths.append(path)
            return path

        try:
            with patch.object(
                pdf_parser,
                "CONFIG",
                replace(pdf_parser.CONFIG, pdf_render_parallelism=1),
            ):
                with patch.object(
                    pdf_parser,
                    "_write_pdf_temp_file",
                    side_effect=record_temp_path,
                ):
                    stream = service.ReadStream(request, None)
                    self.assertEqual(next(stream).meta.image_count, 2)
                    self.assertEqual(len(temp_paths), 1)
                    self.assertTrue(os.path.exists(temp_paths[0]))
                    stream.close()
                    self.assertFalse(os.path.exists(temp_paths[0]))
        finally:
            if stream is not None:
                stream.close()
            service.close()

    def test_opendataloader_streams_filtered_images_and_cleans_up(self):
        config = ReadConfig(parser_engine="opendataloader")
        request = ReadRequest(
            file_content=b"%PDF-1.4 fake",
            file_name="内部.pdf",
            file_type="pdf",
            config=config,
        )
        service = DocReaderServicer(preprocess_runner=_NoopPreprocessRunner())
        created_dirs = []
        stream = None

        fig_buf = io.BytesIO()
        Image.new("RGB", (180, 120), (20, 100, 200)).save(fig_buf, format="PNG")
        fig_bytes = fig_buf.getvalue()
        tiny_buf = io.BytesIO()
        Image.new("RGB", (20, 20), (200, 20, 20)).save(tiny_buf, format="PNG")
        tiny_bytes = tiny_buf.getvalue()

        def fake_convert(pdf_path, output_dir, image_dir, overrides=None):
            created_dirs.append(output_dir)
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            md_path = os.path.join(output_dir, f"{stem}.md")
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "tiny.png"), "wb") as f:
                f.write(tiny_bytes)
            with open(os.path.join(image_dir, "fig.png"), "wb") as f:
                f.write(fig_bytes)
            with open(md_path, "w", encoding="utf-8") as f:
                f.write(
                    "# 内部报告\n\n正文内容足够长以通过最小文本阈值。\n\n"
                    "![tiny](<images/tiny.png>)\n\n"
                    "![fig](<images/fig.png>)\n"
                )

        try:
            with patch(
                "docreader.parser.opendataloader_parser.opendataloader_available",
                return_value=(True, ""),
            ), patch(
                "docreader.parser.opendataloader_parser._run_convert",
                side_effect=fake_convert,
            ):
                stream = service.ReadStream(request, None)
                meta = next(stream).meta
                self.assertEqual(meta.error, "")
                self.assertEqual(meta.image_count, 1)
                self.assertIn("images/fig.png", meta.markdown_content)
                self.assertNotIn("images/tiny.png", meta.markdown_content)
                # Raw conversion work_dir is deleted before streaming starts.
                self.assertFalse(os.path.exists(created_dirs[0]))

                img = next(stream).image
                self.assertEqual(img.original_ref, "images/fig.png")
                self.assertEqual(img.image_data, fig_bytes)

                with self.assertRaises(StopIteration):
                    next(stream)
        finally:
            if stream is not None:
                stream.close()
            service.close()

    def test_opendataloader_convert_error_cleans_up_temp_dir(self):
        config = ReadConfig(parser_engine="opendataloader")
        request = ReadRequest(
            file_content=b"%PDF-1.4 fake",
            file_name="broken.pdf",
            file_type="pdf",
            config=config,
        )
        service = DocReaderServicer(preprocess_runner=_NoopPreprocessRunner())
        created_dirs = []

        def failing_convert(pdf_path, output_dir, image_dir, overrides=None):
            created_dirs.append(output_dir)
            raise RuntimeError("odl jvm boom")

        try:
            with patch(
                "docreader.parser.opendataloader_parser.opendataloader_available",
                return_value=(True, ""),
            ), patch(
                "docreader.parser.opendataloader_parser._run_convert",
                side_effect=failing_convert,
            ):
                frames = list(service.ReadStream(request, None))
            self.assertEqual(len(frames), 1)
            self.assertIn("odl jvm boom", frames[0].meta.error)
            self.assertEqual(len(created_dirs), 1)
            self.assertFalse(os.path.exists(created_dirs[0]))
        finally:
            service.close()

    def test_opendataloader_low_text_after_stripping_falls_back_to_capped_scanned_stream(self):
        import docreader.parser.opendataloader_parser as odl_mod

        config = ReadConfig(parser_engine="opendataloader")
        request = ReadRequest(
            file_content=_scanned_pdf(4),
            file_name="watermark_only.pdf",
            file_type="pdf",
            config=config,
        )
        service = DocReaderServicer(preprocess_runner=_NoopPreprocessRunner())
        created_dirs = []
        tiny_buf = io.BytesIO()
        Image.new("RGB", (16, 16), (128, 128, 128)).save(tiny_buf, format="PNG")
        tiny_bytes = tiny_buf.getvalue()

        def tiny_only_convert(pdf_path, output_dir, image_dir, overrides=None):
            created_dirs.append(output_dir)
            stem = os.path.splitext(os.path.basename(pdf_path))[0]
            os.makedirs(image_dir, exist_ok=True)
            with open(os.path.join(image_dir, "tiny.png"), "wb") as f:
                f.write(tiny_bytes)
            with open(os.path.join(output_dir, f"{stem}.md"), "w", encoding="utf-8") as f:
                f.write("![tiny](<images/tiny.png>)\n")

        try:
            with patch(
                "docreader.parser.opendataloader_parser.opendataloader_available",
                return_value=(True, ""),
            ), patch(
                "docreader.parser.opendataloader_parser._run_convert",
                side_effect=tiny_only_convert,
            ), patch.object(
                odl_mod,
                "CONFIG",
                replace(odl_mod.CONFIG, odl_max_images=2),
            ), patch.object(
                pdf_parser,
                "CONFIG",
                replace(pdf_parser.CONFIG, pdf_render_parallelism=1),
            ):
                frames = list(service.ReadStream(request, None))
                # Also verify unary Read honors odl_max_images on scanned fallback.
                unary_resp = service.Read(request, None)
            self.assertEqual(frames[0].meta.error, "")
            self.assertEqual(frames[0].meta.metadata.get("image_source_type"), "scanned_pdf")
            self.assertEqual(frames[0].meta.image_count, 2)
            self.assertEqual(len(frames) - 1, 2)
            self.assertEqual(len(frames[0].meta.source_blocks), 2)
            self.assertEqual(frames[0].meta.markdown_content.count("!["), 2)
            self.assertEqual(unary_resp.error, "")
            self.assertEqual(len(unary_resp.image_refs), 2)
            self.assertEqual(len(unary_resp.source_blocks), 2)
            self.assertEqual(unary_resp.markdown_content.count("!["), 2)
            self.assertFalse(os.path.exists(created_dirs[0]))
        finally:
            service.close()


if __name__ == "__main__":
    unittest.main()
