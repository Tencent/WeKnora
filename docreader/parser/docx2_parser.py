import logging
from io import BytesIO
from typing import Optional

from docx import Document as WordDocument
from docx.oxml.ns import qn

from docreader.config import CONFIG
from docreader.models.document import Document
from docreader.parser.chain_parser import FirstParser
from docreader.parser.docx_parser import DocxParser
from docreader.parser.markitdown_parser import MarkitdownParser

logger = logging.getLogger(__name__)


def _has_page_break(paragraph) -> bool:
    """Whether a paragraph ends a page, matching the Docx fallback's detection."""
    for run in paragraph.runs:
        xml = run._element.xml
        if "lastRenderedPageBreak" in xml:
            return True
        if "w:br" in xml and 'type="page"' in xml:
            return True
    return bool(paragraph._element.xpath(".//w:sectPr"))


def _limit_docx_pages(content: bytes, max_pages: int) -> bytes:
    """Drop body content after the first `max_pages` pages of a DOCX."""
    try:
        word = WordDocument(BytesIO(content))
    except Exception:
        logger.warning("DOCX page limit skipped: unable to open document")
        return content

    page = 0
    last_kept = None
    for paragraph in word.paragraphs:
        if _has_page_break(paragraph):
            page += 1
            if page >= max_pages:
                last_kept = paragraph._element
                break
    if last_kept is None:
        return content

    removing = False
    for child in list(word.element.body):
        if not removing:
            if child is last_kept:
                removing = True
            continue
        if child.tag == qn("w:sectPr"):
            continue
        word.element.body.remove(child)

    out = BytesIO()
    word.save(out)
    return out.getvalue()


class Docx2Parser(FirstParser):
    _parser_cls = (MarkitdownParser, DocxParser)

    def __init__(self, max_pages: Optional[int] = None, **kwargs):
        super().__init__(max_pages=max_pages, **kwargs)
        self.max_pages = CONFIG.docx_max_pages if max_pages is None else max_pages
        if self.max_pages <= 0:
            self.max_pages = 0

    def parse_into_text(self, content: bytes) -> Document:
        """Apply the page limit before dispatching to the parsers."""
        if self.max_pages > 0:
            content = _limit_docx_pages(content, self.max_pages)
        return super().parse_into_text(content)


if __name__ == "__main__":
    logging.basicConfig(level=logging.DEBUG)

    your_file = "/path/to/your/file.docx"
    parser = Docx2Parser(separators=[".", "?", "!", "。", "？", "！"])
    with open(your_file, "rb") as f:
        content = f.read()

        document = parser.parse(content)
        for cc in document.chunks:
            logger.info(f"chunk: {cc}")

        # document = parser.parse_into_text(content)
        # logger.info(f"docx content: {document.content}")
        # logger.info(f"find images {document.images.keys()}")
