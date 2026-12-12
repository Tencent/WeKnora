"""Characterization tests for the chain-of-responsibility parsers.

FirstParser and PipelineParser are pure routing/accumulation logic with no
external dependencies, but they had no direct test coverage: their contracts
(first-success short-circuit, exception fallthrough, pipeline output
re-encoding, image/metadata accumulation) were only exercised indirectly
through format-specific parser tests.
"""

import unittest

from docreader.models.document import Document
from docreader.parser.base_parser import BaseParser
from docreader.parser.chain_parser import FirstParser, PipelineParser


class FakeParser(BaseParser):
    """Scripted parser: returns canned documents or raises, recording calls."""

    def __init__(self, document=None, error=None, **kwargs):
        super().__init__(**kwargs)
        self._document = document if document is not None else Document()
        self._error = error
        self.calls = []

    def parse_into_text(self, content):
        self.calls.append(content)
        if self._error is not None:
            raise self._error
        return self._document


class UpperAdder(BaseParser):
    """Appends a suffix to the incoming text, proving stage chaining."""

    def __init__(self, suffix, **kwargs):
        super().__init__(**kwargs)
        self.suffix = suffix

    def parse_into_text(self, content):
        return Document(content=content.decode("utf-8") + self.suffix)


class ImageMetaParser(BaseParser):
    def __init__(self, content, images, metadata, **kwargs):
        super().__init__(**kwargs)
        self._content = content
        self._images = images
        self._metadata = metadata

    def parse_into_text(self, content):
        return Document(
            content=self._content,
            images=dict(self._images),
            metadata=dict(self._metadata),
        )


def _scripted(*parsers):
    """Build one class per prepared parser instance, in dispatch order.

    FirstParser/PipelineParser instantiate every registered class with the
    caller's args, so each fake class re-dispatches to its prepared object.
    """
    classes = []
    for prepared in parsers:
        class _Scripted(BaseParser):
            def __new__(cls, *args, _prepared=prepared, **kwargs):
                return _prepared

        _Scripted.__name__ = f"Scripted{id(prepared):x}"
        classes.append(_Scripted)
    return tuple(classes)


class TestFirstParser(unittest.TestCase):
    def test_returns_the_first_valid_document(self):
        first = FakeParser(document=Document(content="first"))
        second = FakeParser(document=Document(content="second"))
        chained = FirstParser.create(*_scripted(first, second))()
        document = chained.parse_into_text(b"payload")
        self.assertEqual(document.content, "first")
        # The first parser's result short-circuits the chain.
        self.assertEqual(first.calls, [b"payload"])
        self.assertEqual(second.calls, [])

    def test_moves_past_invalid_documents(self):
        empty = FakeParser(document=Document())  # no content -> not valid
        good = FakeParser(document=Document(content="good"))
        chained = FirstParser.create(*_scripted(empty, good))()
        document = chained.parse_into_text(b"payload")
        self.assertEqual(document.content, "good")
        self.assertEqual(empty.calls, [b"payload"])
        self.assertEqual(good.calls, [b"payload"])

    def test_moves_past_exceptions(self):
        failing = FakeParser(error=RuntimeError("boom"))
        good = FakeParser(document=Document(content="recovered"))
        chained = FirstParser.create(*_scripted(failing, good))()
        document = chained.parse_into_text(b"payload")
        self.assertEqual(document.content, "recovered")
        self.assertEqual(failing.calls, [b"payload"])
        self.assertEqual(good.calls, [b"payload"])

    def test_returns_empty_document_when_all_fail(self):
        a = FakeParser(document=Document())
        b = FakeParser(error=ValueError("nope"))
        chained = FirstParser.create(*_scripted(a, b))()
        document = chained.parse_into_text(b"payload")
        self.assertIsInstance(document, Document)
        self.assertEqual(document.content, "")

    def test_create_builds_a_named_subclass(self):
        first = FakeParser(document=Document(content="x"))
        second = FakeParser(document=Document(content="y"))
        chained_cls = FirstParser.create(*_scripted(first, second))
        self.assertTrue(issubclass(chained_cls, FirstParser))
        self.assertIn("Scripted", chained_cls.__name__)


class TestPipelineParser(unittest.TestCase):
    def test_feeds_each_output_to_the_next_stage(self):
        first = UpperAdder("-one")
        second = UpperAdder("-two")
        chained = PipelineParser.create(*_scripted(first, second))()
        document = chained.parse_into_text(b"base")
        self.assertEqual(document.content, "base-one-two")

    def test_accumulates_images_and_metadata(self):
        first = ImageMetaParser(
            "stage1", {"img1.png": "data1"}, {"source": "one", "shared": "first"}
        )
        second = ImageMetaParser(
            "stage2", {"img2.png": "data2"}, {"pages": 2, "shared": "second"}
        )
        chained = PipelineParser.create(*_scripted(first, second))()
        document = chained.parse_into_text(b"payload")
        self.assertEqual(document.content, "stage2")
        self.assertEqual(
            document.images, {"img1.png": "data1", "img2.png": "data2"}
        )
        # Later stages win on conflicting keys, matching dict.update order.
        self.assertEqual(
            document.metadata,
            {"source": "one", "pages": 2, "shared": "second"},
        )


if __name__ == "__main__":
    unittest.main()
