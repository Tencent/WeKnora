"""Protected local wire contracts also apply to the lazy parser entry point."""

import json
import unittest
from types import SimpleNamespace

from docreader.main import DocReaderServicer
from docreader.models.document import Chunk, ChunkingPolicy, Document, ParsedSegment
from docreader.parser.stream import ParsedDocumentStream, StreamedImage
from docreader.proto.docreader_pb2 import (
    CHUNKING_POLICY_PRESERVE_PARSER_CHUNKS, ReadConfig, ReadRequest,
)


class StreamWireCompatibilityTest(unittest.TestCase):
    def _service(self, result):
        calls, closed = [], []

        def parse_file(*args, **kwargs):
            calls.append((args, kwargs))
            return ParsedDocumentStream(
                document=result, image_count=1,
                images=iter([StreamedImage("images/source.jpg", b"original-image")]),
                _cleanup=lambda: closed.append(True),
            )

        service = object.__new__(DocReaderServicer)
        service.parser = SimpleNamespace(parse_file=lambda *a, **kw: result, parse_file_stream=parse_file)
        return service, calls, closed

    def test_lazy_header_preserves_row_chunks_source_and_semantic_budget(self):
        content = "记录00123，百分比12.50%😀\r\n"
        result = Document(content=content, segments=[ParsedSegment(
            seq=0, start=0, end=len(content), metadata={"parser.sheet": "规格"},
            chunking_policy=ChunkingPolicy.PRESERVE_PARSER_CHUNKS,
            chunks=[Chunk(content=content, seq=0, start=0, end=len(content), metadata={"parser.row": "2"})],
        )], source_blocks=[{"start": 0, "end": len(content), "locator": {
            "type": "sheet", "sheet": "规格", "row_start": 2, "row_end": 2, "mapping": "exact",
        }}])
        service, calls, closed = self._service(result)
        config = ReadConfig(parser_semantic_chunk_max_chars=2048)
        frames = list(service.ReadStream(ReadRequest(
            file_name="rows.xlsx", file_type="xlsx", file_content=b"source", config=config,
        ), None))
        self.assertEqual(len(frames), 2)
        meta = frames[0].meta
        self.assertFalse(meta.error)
        self.assertEqual(meta.markdown_content, content)
        self.assertEqual(meta.image_count, 1)
        self.assertEqual(meta.parsed_segments[0].chunking_policy, CHUNKING_POLICY_PRESERVE_PARSER_CHUNKS)
        self.assertEqual(meta.parsed_segments[0].parsed_chunks[0].metadata["parser.row"], "2")
        self.assertEqual(meta.parsed_segments[0].end, len(content))
        self.assertEqual(json.loads(meta.source_blocks[0].locator_json)["row_start"], 2)
        self.assertEqual(frames[1].image.image_data, b"original-image")
        self.assertEqual(calls[0][1]["engine_overrides"]["parser_semantic_chunk_max_chars"], "2048")
        self.assertEqual(closed, [True])

    def test_invalid_preserved_chunks_close_stream_without_publishing_images(self):
        result = Document(content="one", chunking_policy=ChunkingPolicy.PRESERVE_PARSER_CHUNKS,
                          chunks=[Chunk(content="one", seq=0, start=1, end=3)])
        service, _, closed = self._service(result)
        frames = list(service.ReadStream(ReadRequest(file_name="rows.xlsx"), None))
        self.assertEqual(len(frames), 1)
        self.assertTrue(frames[0].meta.error)
        self.assertFalse(frames[0].meta.markdown_content)
        self.assertEqual(closed, [True])

    def test_empty_lazy_document_keeps_failure_category_and_closes(self):
        service, _, closed = self._service(Document(content=""))
        frames = list(service.ReadStream(ReadRequest(file_name="empty.pdf"), None))
        self.assertEqual(len(frames), 1)
        self.assertEqual(frames[0].meta.metadata["parser_failure_code"], "empty_parsed_content")
        self.assertEqual(closed, [True])

    def test_legacy_facade_without_streaming_keeps_materialized_behavior(self):
        service = object.__new__(DocReaderServicer)
        service.parser = SimpleNamespace(parse_file=lambda *a, **kw: Document(content="legacy"))
        frames = list(service.ReadStream(ReadRequest(file_name="legacy.txt"), None))
        self.assertEqual(len(frames), 1)
        self.assertEqual(frames[0].meta.markdown_content, "legacy")


if __name__ == "__main__":
    unittest.main()
