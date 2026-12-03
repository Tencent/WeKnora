"""Real gRPC client cancellation must release the parser's source file."""

import os
import threading
import unittest
from concurrent.futures import ThreadPoolExecutor
from dataclasses import replace
from unittest.mock import patch

import grpc

from docreader.main import DocReaderServicer
from docreader.parser import pdf_parser
from docreader.proto import docreader_pb2_grpc
from docreader.proto.docreader_pb2 import ReadConfig, ReadRequest
from docreader.tests.test_docreader_stream import _scanned_pdf


class PDFStreamRPCCancelTest(unittest.TestCase):
    def test_client_cancel_during_first_render_closes_source_before_next_page(self):
        started, release, canceled, cleaned = (threading.Event() for _ in range(4))
        paths, renders = [], []
        real_render = pdf_parser._render_page_to_jpeg
        real_write = pdf_parser._write_pdf_temp_file
        real_unlink = pdf_parser._unlink_pdf_temp_file

        def render(*args, **kwargs):
            renders.append(True)
            started.set()
            if not release.wait(5):
                raise TimeoutError("test render gate was not released")
            return real_render(*args, **kwargs)

        def write(content):
            path = real_write(content)
            paths.append(path)
            return path

        def unlink(path):
            real_unlink(path)
            cleaned.set()

        class Service(DocReaderServicer):
            def ReadStream(self, request, context):
                context.add_callback(canceled.set)
                yield from super().ReadStream(request, context)

        executor = ThreadPoolExecutor(max_workers=2)
        server = grpc.server(executor)
        docreader_pb2_grpc.add_DocReaderServicer_to_server(Service(), server)
        port = server.add_insecure_port("127.0.0.1:0")
        self.assertGreater(port, 0)
        channel = grpc.insecure_channel(f"127.0.0.1:{port}")
        rpc = None
        with patch.object(pdf_parser, "CONFIG", replace(pdf_parser.CONFIG, pdf_render_parallelism=1)), \
                patch.object(pdf_parser, "_render_page_to_jpeg", new=render), \
                patch.object(pdf_parser, "_write_pdf_temp_file", new=write), \
                patch.object(pdf_parser, "_unlink_pdf_temp_file", new=unlink):
            try:
                server.start()
                config = ReadConfig()
                config.parser_engine_overrides["pdf_force_scanned"] = "true"
                rpc = docreader_pb2_grpc.DocReaderStub(channel).ReadStream(ReadRequest(
                    file_name="cancel.pdf", file_type="pdf", file_content=_scanned_pdf(4), config=config,
                ), timeout=15)
                self.assertEqual(next(rpc).meta.image_count, 4)
                self.assertTrue(started.wait(5))
                self.assertEqual(len(paths), 1)
                self.assertTrue(os.path.exists(paths[0]))
                self.assertTrue(rpc.cancel())
                self.assertTrue(canceled.wait(5))
                release.set()
                self.assertTrue(cleaned.wait(5), "canceled RPC retained its owned temporary PDF")
                self.assertFalse(os.path.exists(paths[0]))
                self.assertEqual(len(renders), 1, "canceled client must not render the remaining pages")
            finally:
                release.set()
                if rpc is not None:
                    rpc.cancel()
                channel.close()
                server.stop(0).wait(5)
                executor.shutdown(wait=True)


if __name__ == "__main__":
    unittest.main()
