"""
Markdown Parser Module

This module provides comprehensive Markdown parsing functionality including:
- Table formatting and standardization
- Base64 image extraction and conversion
- Image path replacement and URL generation
- Pipeline-based parsing with multiple stages

The parser uses a pipeline approach to process Markdown content through
multiple stages: table formatting -> image processing.
"""

import base64
import logging
import os
import re
import uuid
from itertools import groupby
from typing import Callable, Dict, Iterable, List, Match, Optional, Tuple

from docreader.models.document import Document
from docreader.parser.base_parser import BaseParser
from docreader.parser.chain_parser import PipelineParser
from docreader.utils import endecode

# Get logger object
logger = logging.getLogger(__name__)

_SEPARATOR_CELL = re.compile(r"^:?-{3,}:?$")
# A backslash escape, or a bare pipe. Scanning both keeps an escaped pipe
# (``\|``) out of the cell delimiters without a lookbehind, in linear time.
_ESCAPE_OR_PIPE = re.compile(r"\\.|\|", re.DOTALL)
# Cells of a GFM alignment row as matched by the previous ``align_pattern``.
# Looser than ``_SEPARATOR_CELL``: any non-empty run of ``:``/``-`` qualifies.
_ALIGNMENT_CELL = re.compile(r"^[:-]+$")
_CODE_FENCE = re.compile(r" {0,3}(`{3,}|~{3,})(.*)$")
_BLOCK_QUOTE_MARKER = re.compile(r" {0,3}>[ \t]?")
_LIST_MARKER = re.compile(r" {0,3}([-+*]|[0-9]{1,9}[.)])( +|$)")
_LEADING_SPACES = re.compile(r" *")
_ATX_HEADING = re.compile(r"#{1,6}(?: |$)")
_THEMATIC_BREAK = re.compile(r"(?:-(?: *-){2,}|\*(?: *\*){2,}|_(?: *_){2,}) *$")
_SETEXT_UNDERLINE = re.compile(r"(?:=+|-+) *$")
# shortcut: explicit ATX and paragraph-interrupting list markers, use a
# source-position-aware Markdown parser if broader block handling is needed.
_INLINE_BLOCK_START = re.compile(
    r"^ {0,3}(?:>[ \t]{0,4})*"
    r"(?:(?P<heading>#{1,6}(?=[ \t]|\r?$)[^\n]*)|(?:[-+*]|1[.)])[ \t]+(?=\S))",
    re.MULTILINE,
)


def _transform_outside_fences(content: str, transform: Callable[[str], str]) -> str:
    """Transform prose while leaving fenced code and its line endings intact."""
    out: List[str] = []
    pending: List[str] = []
    fence: Optional[str] = None
    fence_depth = 0

    def flush_pending() -> None:
        if pending:
            out.append(transform("\n".join(pending)))
            pending.clear()

    for line in content.split("\n"):
        prefix_end = 0
        quote_depth = 0
        while quote := _BLOCK_QUOTE_MARKER.match(line, prefix_end):
            prefix_end = quote.end()
            quote_depth += 1
        marker = _CODE_FENCE.fullmatch(line[prefix_end:].removesuffix("\r"))

        # An unclosed fence ends when its block quote ends.
        if fence is not None and quote_depth < fence_depth:
            fence = None
        if fence is not None:
            out.append(line)
            if (
                quote_depth == fence_depth
                and marker
                and marker[1][0] == fence[0]
                and len(marker[1]) >= len(fence)
                and not marker[2].strip(" \t")
            ):
                fence = None
        elif marker and (marker[1][0] != "`" or "`" not in marker[2]):
            flush_pending()
            fence = marker[1]
            fence_depth = quote_depth
            out.append(line)
        else:
            pending.append(line)
    flush_pending()
    return "\n".join(out)


def _image_code_block_flags(lines: Iterable[str]) -> Iterable[bool]:
    """Identify code block lines before looking for inline images."""
    containers: list[Optional[int]] = []  # None is a quote, int is list indentation.
    paragraph = False
    fence = None

    for line in lines:
        expanded = line.removesuffix("\r").expandtabs(4)
        content_end = len(expanded.rstrip(" "))
        start = 0
        depth = 0
        for indent in containers:
            if indent is None:
                quote = _BLOCK_QUOTE_MARKER.match(expanded, start)
                if not quote:
                    break
                start = quote.end()
            elif expanded.startswith(" " * indent, start):
                start += indent
            else:
                break
            depth += 1

        if fence is not None:
            if depth == len(containers):
                marker = _CODE_FENCE.fullmatch(expanded, start)
                if (
                    marker
                    and marker[1][0] == fence[0]
                    and len(marker[1]) >= len(fence)
                    and not marker[2].strip(" ")
                ):
                    fence = None
                yield True
                continue
            if start >= content_end and None not in containers[depth:]:
                # An unindented blank line can still be inside a list fence.
                yield True
                continue
            fence = None

        if start >= content_end:
            paragraph = False
            # Blank lines can separate paragraphs in a list, but cannot
            # continue a block quote without its marker.
            for index in range(depth, len(containers)):
                if containers[index] is None:
                    del containers[index:]
                    break
            yield False
            continue

        # Scan new container markers before measuring the remaining indent.
        while True:
            indent_end = _LEADING_SPACES.match(expanded, start).end()
            if indent_end - start >= 4:
                if not paragraph:
                    del containers[depth:]
                yield not paragraph
                break

            marker = _CODE_FENCE.fullmatch(expanded, start)
            if marker and (marker[1][0] != "`" or "`" not in marker[2]):
                del containers[depth:]
                fence = marker[1]
                paragraph = False
                yield True
                break
            if _ATX_HEADING.match(expanded, indent_end) or _THEMATIC_BREAK.fullmatch(
                expanded, indent_end
            ):
                del containers[depth:]
                paragraph = False
                yield False
                break
            if (
                paragraph
                and depth == len(containers)
                and _SETEXT_UNDERLINE.fullmatch(expanded, indent_end)
            ):
                paragraph = False
                yield False
                break

            quote = _BLOCK_QUOTE_MARKER.match(expanded, start)
            item = _LIST_MARKER.match(expanded, start)
            if quote:
                container = None
                end = quote.end()
            elif item and (
                not paragraph
                or depth < len(containers)
                or (item[1] in {"-", "+", "*", "1.", "1)"} and item.end() < len(expanded))
            ):
                # More than four spaces after a marker starts indented code
                # in the item, with one space belonging to the marker.
                end = item.end()
                if len(item[2]) > 4 or end == len(expanded):
                    end = item.end(1) + 1
                container = end - start
            else:
                # A paragraph may continue lazily without its container prefix.
                if not paragraph:
                    del containers[depth:]
                paragraph = True
                yield False
                break
            del containers[depth:]
            containers.append(container)
            depth += 1
            start = end
            paragraph = False
            if start >= content_end:
                yield False
                break


def _inline_code_spans(content: str) -> list[tuple[int, int]]:
    """Find paired backtick runs without rescanning unmatched suffixes."""
    tokens = list(re.finditer(r"`+|\n[ \t\r]*\n", content))
    boundaries = []
    for block in _INLINE_BLOCK_START.finditer(content):
        boundaries.append(block.start())
        if block["heading"] is not None:
            boundaries.append(block.end())  # A heading has its own inline content.

    following: dict[int, int] = {}
    closers: dict[int, int] = {}
    for i in range(len(tokens) - 1, -1, -1):
        token = tokens[i]
        while boundaries and boundaries[-1] > token.start():
            following.clear()
            boundaries.pop()
        if token[0].startswith("\n"):
            following.clear()  # Inline code cannot cross a blank paragraph.
            continue
        start = token.start()
        while start > 0 and content[start - 1] == "\\":
            start -= 1
        # Outside code, an odd backslash run escapes the first backtick.
        length = len(token[0]) - (token.start() - start) % 2
        if length in following:
            closers[i] = following[length]
        following[len(token[0])] = i

    spans: list[tuple[int, int]] = []
    i = 0
    while i < len(tokens):
        closing = closers.get(i)
        if closing is None:
            i += 1
        else:
            spans.append((tokens[i].start(), tokens[closing].end()))
            i = closing + 1
    return spans


class MarkdownTableUtil:
    """Utility class for formatting Markdown tables.

    This class standardizes Markdown table formatting by:
    - Normalizing column alignment markers (e.g., :---, :---:, ---:)
    - Adding consistent spacing around pipes (|)
    - Preserving indentation levels
    - Handling both header rows and data rows

    Example:
        Input:  |姓名|年龄|城市|
                |:---|---:|:---:|
                |张三|25|北京|

        Output: | 姓名 | 年龄 | 城市 |
                | :--- | ---: | :---: |
                | 张三 | 25 | 北京 |
    """

    @staticmethod
    def _split_row_cells(row_line: str) -> List[str]:
        """Split a markdown table row into cells, preserving empty cells.

        As in GFM, a pipe escaped as ``\\|`` is text inside its cell rather
        than a cell delimiter.
        """
        inner = row_line.strip()
        if not inner.startswith("|"):
            return []
        parts: List[str] = []
        start = 0
        for match in _ESCAPE_OR_PIPE.finditer(inner):
            if match.group() == "|":
                parts.append(inner[start:match.start()])
                start = match.end()
        parts.append(inner[start:])
        if parts and parts[0].strip() == "":
            parts = parts[1:]
        if parts and parts[-1].strip() == "":
            parts = parts[:-1]
        return [part.strip() for part in parts]

    @staticmethod
    def _is_table_row(line: str) -> bool:
        stripped = line.strip()
        return stripped.startswith("|") and "|" in stripped[1:]

    @classmethod
    def _is_separator_row(cls, line: str) -> bool:
        cells = cls._split_row_cells(line)
        return bool(cells) and all(_SEPARATOR_CELL.match(cell) for cell in cells)

    @classmethod
    def _is_alignment_row(cls, line: str) -> bool:
        """Detect a GFM alignment row, matching the previous ``align_pattern``.

        Deliberately looser than :meth:`_is_separator_row` (which needs three
        or more dashes per cell) so formatting output is unchanged for rows
        like ``| - | - |``.
        """
        cells = cls._split_row_cells(line)
        return bool(cells) and all(_ALIGNMENT_CELL.match(cell) for cell in cells)

    @classmethod
    def _is_empty_row(cls, line: str) -> bool:
        cells = cls._split_row_cells(line)
        return bool(cells) and all(cell == "" for cell in cells)

    @classmethod
    def _separator_row_for(cls, header_line: str) -> str:
        cells = cls._split_row_cells(header_line)
        return "| " + " | ".join("---" for _ in cells) + " |"

    @classmethod
    def _normalize_table_block(cls, block: List[str]) -> List[str]:
        """Fix MarkItDown-style tables: drop bogus prefix rows, ensure GFM delimiter."""
        while block and cls._is_empty_row(block[0]):
            block.pop(0)
        if block and cls._is_separator_row(block[0]):
            block.pop(0)
        # GFM/marked need "| --- |" after the first row. Headerless Word tables
        # only have data rows after we strip the fake empty+separator prefix.
        if len(block) >= 2 and not cls._is_separator_row(block[1]):
            sep = cls._separator_row_for(block[0])
            block = [block[0], sep] + block[1:]
        return block

    def normalize_spurious_table_prefixes(self, content: str) -> str:
        """Remove bogus empty/separator prefix rows from MarkItDown table output."""
        lines = content.split("\n")
        out: List[str] = []
        i = 0
        while i < len(lines):
            line = lines[i]
            if not self._is_table_row(line):
                out.append(line)
                i += 1
                continue
            block: List[str] = []
            while i < len(lines) and self._is_table_row(lines[i]):
                block.append(lines[i])
                i += 1
            out.extend(self._normalize_table_block(block))
        return "\n".join(out)

    def format_table(self, content: str) -> str:
        """Normalize tables outside fenced code blocks, preserving code examples."""
        unified = content.replace("\r\n", "\n").replace("\r", "\n")
        return _transform_outside_fences(unified, self._format_table_block)

    def _format_table_block(self, content: str) -> str:
        """Format all Markdown tables in the content.

        Line-based and regex-free: only well-formed rows (leading *and*
        trailing ``|``, with at least one cell) are treated as tables, so a
        malformed row can never trigger the catastrophic backtracking
        described in https://github.com/Tencent/WeKnora/issues/2768.
        CRLF/CR input is normalized to LF before scanning.

        Args:
            content: Raw Markdown text containing tables

        Returns:
            Formatted Markdown text with standardized table formatting
        """

        def format_alignment_row(prefix: str, columns: List[str]) -> str:
            """Standardize an alignment row, preserving ``:`` markers."""
            processed = []
            for col in columns:
                # Preserve left alignment marker (:---)
                left_colon = ":" if col.startswith(":") else ""
                # Preserve right alignment marker (---:)
                right_colon = ":" if col.endswith(":") else ""
                processed.append(left_colon + "---" + right_colon)
            return prefix + "| " + " | ".join(processed) + " |"

        def format_data_row(prefix: str, columns: List[str]) -> str:
            """Standardize a header or data row."""
            return prefix + "| " + " | ".join(columns) + " |"

        # Unify CRLF/CR first so a trailing ``\r`` left by split("\n") cannot
        # be mistaken for "ends with |" via str.rstrip(), and so we do not
        # emit mixed line endings. Trailing newlines are preserved.
        unified = content.replace("\r\n", "\n").replace("\r", "\n")
        lines = unified.split("\n")
        out: List[str] = []
        for line in lines:
            stripped = line.lstrip(" \t")
            # A row must both begin and end with a pipe to be a table row;
            # anything else is passed through unchanged. This also keeps
            # unclosed rows (the old regex's exponential worst case) cheap.
            # rstrip only spaces/tabs (old ``\|[\t ]*$``), not all whitespace.
            if stripped.startswith("|") and line.rstrip(" \t").endswith("|"):
                prefix = line[: len(line) - len(stripped)]
                columns = self._split_row_cells(line)
                # Lone "|" is not a table row: the old line_pattern required
                # opening *and* closing pipes. Formatting it to "|  |" would
                # let normalize_spurious_table_prefixes drop the line.
                if not columns:
                    out.append(line)
                elif self._is_alignment_row(line):
                    out.append(format_alignment_row(prefix, columns))
                else:
                    out.append(format_data_row(prefix, columns))
            else:
                out.append(line)
        return self.normalize_spurious_table_prefixes("\n".join(out))

    @staticmethod
    def _self_test():
        test_content = """
# 测试表格
普通文本---不会被匹配

## 表格1（无前置空格）

| 姓名   | 年龄  | 城市          |
|      :---------- | -------: | :------      |
| 张三 | 25 | 北京 |

## 表格3（前置4个空格+首尾|）
    |   产品   |   价格   |   库存   |
    | :-------------: | ----------- | :-----------: |
    | 手机 | 5999       | 100 |
"""
        util = MarkdownTableUtil()
        format_content = util.format_table(test_content)
        print(format_content)


class MarkdownTableFormatter(BaseParser):
    """Parser for formatting Markdown tables.

    This parser standardizes the formatting of all Markdown tables in the
    document to ensure consistent spacing and alignment markers.

    Example:
        >>> formatter = MarkdownTableFormatter()
        >>> content = b"|Name|Age|\n|---|---|\n|John|30|"
        >>> doc = formatter.parse_into_text(content)
        >>> print(doc.content)
        | Name | Age |
        | --- | --- |
        | John | 30 |
    """

    def __init__(self, **kwargs):
        super().__init__(**kwargs)
        self.table_helper = MarkdownTableUtil()

    def parse_into_text(self, content: bytes) -> Document:
        """Parse and format Markdown tables.

        Args:
            content: Raw Markdown content as bytes

        Returns:
            Document with formatted table content
        """
        # Decode bytes to string with automatic encoding detection
        text = endecode.decode_bytes(content)
        # Format all tables in the content
        text = self.table_helper.format_table(text)
        return Document(content=text)


class MarkdownImageUtil:
    """Utility class for handling images in Markdown.

    This class provides functionality to:
    - Extract base64-encoded images from Markdown
    - Extract image paths from Markdown
    - Replace image paths with new URLs
    - Convert base64 images to binary format

    Supported formats:
    - Base64 embedded images: ![alt](data:image/png;base64,iVBORw0...)
    - Regular image links: ![alt](path/to/image.png)
    """

    def __init__(self):
        # Pattern to match base64 embedded images
        # Captures alt text, image format, base64 data, and an optional title.
        # Keep literal ] in alt text, but stop at a preceding image's own
        # destination or reference label so its opener cannot claim this image.
        # MIME subtype uses [^;]+ to handle types with hyphens like x-emf.
        # Match the base64 run atomically to avoid backtracking on long images.
        self.b64_pattern = re.compile(
            r"!\[((?:\\[^\n]|[^]\\\n]|\](?![\[(]))*)\]\(data:image/([^;]+);base64,"
            r"(?:(?=(?P<data>[A-Za-z0-9+/= \t\r\n]+))(?P=data)"
            r"(?:(?<=[ \t\r\n])(?P<title>"
            r"\"(?:\\.|[^\"\\])*\"|'(?:\\.|[^'\\])*'|\((?:\\.|[^()\\])*\)))?"
            r"[ \t\r\n]*|(?P<raw>[^)]+))\)"
        )
        # Pattern to match regular image syntax (alt text allows ])
        self.image_pattern = re.compile(r"!\[(.*?)\]\(([^)]+)\)")
        # Pattern for replacing image paths
        self.replace_pattern = re.compile(r"!\[(.*?)\]\(([^)]+)\)")

    def extract_image(
        self,
        content: str,
        path_prefix: Optional[str] = None,
        replace: bool = True,
    ) -> Tuple[str, List[str]]:
        """Extract image paths from Markdown content.

        Args:
            content: Markdown text containing images
            path_prefix: Optional prefix to add to image paths
            replace: Whether to replace image syntax in content

        Returns:
            Tuple of (processed_text, list_of_image_paths)

        Example:
            >>> util = MarkdownImageUtil()
            >>> text, images = util.extract_image("![logo](img/logo.png)")
            >>> print(images)
            ['img/logo.png']
        """
        # List to store extracted image paths
        images: List[str] = []

        def repl(match: Match[str]) -> str:
            """Replacement function for each image match."""
            title = match.group(1)  # Alt text
            image_path = match.group(2)  # Image path

            # Add prefix if specified
            if path_prefix:
                image_path = f"{path_prefix}/{image_path}"

            images.append(image_path)

            # Keep original if replace is False
            if not replace:
                return match.group(0)

            # Replace image path with potentially prefixed path
            return f"![{title}]({image_path})"

        text = self.image_pattern.sub(repl, content)
        logger.debug(f"Extracted {len(images)} images from markdown")
        return text, images

    def extract_base64(
        self,
        content: str,
        path_prefix: Optional[str] = None,
        replace: bool = True,
    ) -> Tuple[str, Dict[str, bytes]]:
        """Extract and decode base64 images outside code blocks and spans.

        This method finds all base64-encoded images in the Markdown content,
        decodes them to binary format, generates unique filenames, and
        optionally replaces them with file path references.

        Args:
            content: Markdown text containing base64 images
            path_prefix: Optional directory prefix for generated paths
            replace: Whether to replace base64 syntax with file paths

        Returns:
            Tuple of (processed_text, dict_of_path_to_bytes)

        Example:
            >>> util = MarkdownImageUtil()
            >>> text = "![logo](data:image/png;base64,iVBORw0KGg...)"
            >>> new_text, images = util.extract_base64(text, "images")
            >>> print(new_text)
            ![logo](images/uuid.png)
            >>> print(len(images))
            1
        """
        if "data:image/" not in content:
            return content, {}

        # Dictionary mapping generated file paths to binary image data
        images: Dict[str, bytes] = {}

        def repl(match: Match[str]) -> str:
            """Replacement function for each base64 image match."""
            title = match.group(1)  # Alt text
            img_ext = match.group(2)  # Image format (png, jpg, etc.)
            img_b64 = match.group("data") or match.group("raw")
            image_title = match.group("title")

            # Decode base64 string to bytes
            image_byte = endecode.encode_image(img_b64, errors="ignore")
            if not image_byte:
                logger.error(f"Failed to decode base64 image skip it: {img_b64}")
                return title  # Return just the alt text if decode fails

            # Generate unique filename with original extension
            image_path = f"{uuid.uuid4()}.{img_ext}"
            if path_prefix:
                image_path = f"{path_prefix}/{image_path}"
            images[image_path] = image_byte

            # Keep original base64 if replace is False
            if not replace:
                return match.group(0)

            # Replace base64 data with file path reference
            suffix = f" {image_title}" if image_title else ""
            return f"![{title}]({image_path}{suffix})"

        def extract_prose(prose: str) -> str:
            spans = iter(_inline_code_spans(prose))
            span = next(spans, None)

            def replace_image(match: Match[str]) -> str:
                nonlocal span
                escapes = 0
                index = match.start() - 1
                while index >= 0 and match.string[index] == "\\":
                    escapes += 1
                    index -= 1
                if escapes % 2:
                    # An odd backslash run escapes the marker, so Markdown
                    # renders text here rather than an image.
                    return match.group(0)
                while span is not None and span[1] <= match.start():
                    span = next(spans, None)
                if span is not None and span[0] <= match.start() < span[1]:
                    return match.group(0)
                return repl(match)

            return self.b64_pattern.sub(replace_image, prose)

        lines = content.split("\n")
        chunks = []
        for is_code, group in groupby(
            zip(_image_code_block_flags(lines), lines), key=lambda entry: entry[0]
        ):
            chunk = "\n".join(line for _, line in group)
            chunks.append(chunk if is_code else extract_prose(chunk))
        text = "\n".join(chunks)
        logger.debug(f"Extracted {len(images)} base64 images from markdown")
        return text, images

    def replace_path(self, content: str, images: Dict[str, str]) -> str:
        """Replace image paths in Markdown with new URLs.

        This method is typically used to replace local file paths with
        uploaded URLs after images have been stored.

        Args:
            content: Markdown text with image references
            images: Mapping of old paths to new URLs

        Returns:
            Markdown text with updated image URLs

        Example:
            >>> util = MarkdownImageUtil()
            >>> content = "![logo](temp/img.png)"
            >>> mapping = {"temp/img.png": "https://cdn.com/img.png"}
            >>> result = util.replace_path(content, mapping)
            >>> print(result)
            ![logo](https://cdn.com/img.png)
        """
        # Track which paths were actually replaced
        content_replace: set = set()

        def repl(match: Match[str]) -> str:
            """Replacement function for each image match."""
            title = match.group(1)  # Alt text
            image_path = match.group(2)  # Current image path

            # Only replace if path exists in mapping
            if image_path not in images:
                return match.group(0)  # Keep original

            content_replace.add(image_path)
            # Get new URL from mapping
            image_path = images[image_path]
            return f"![{title}]({image_path})" if image_path else title

        text = self.replace_pattern.sub(repl, content)
        logger.debug(f"Replaced {len(content_replace)} images in markdown")
        return text

    @staticmethod
    def _self_test():
        your_content = "test![](data:image/png;base64,iVBORw0KGgoAAAA)test"
        image_handle = MarkdownImageUtil()
        text, images = image_handle.extract_base64(your_content)
        print(text)

        for image_url, image_byte in images.items():
            with open(image_url, "wb") as f:
                f.write(image_byte)


class MarkdownImageBase64(BaseParser):
    """Parser for extracting base64 images from Markdown.

    Extracts base64-encoded images, replaces them with path references,
    and returns the raw image data in Document.images for the Go-side
    ImageResolver (or main.py _resolve_images) to handle storage.
    """

    def __init__(self, **kwargs):
        super().__init__(**kwargs)
        self.image_helper = MarkdownImageUtil()

    def parse_into_text(self, content: bytes) -> Document:
        text = endecode.decode_bytes(content)
        text, img_b64 = self.image_helper.extract_base64(text, path_prefix="images")

        images: Dict[str, str] = {}
        for ipath, raw_bytes in img_b64.items():
            images[ipath] = base64.b64encode(raw_bytes).decode()

        logger.debug("Extracted %d base64 images from markdown", len(images))
        return Document(content=text, images=images)


class MarkdownParser(PipelineParser):
    """Complete Markdown parser using pipeline approach.

    This parser processes Markdown content through multiple stages:
    1. MarkdownTableFormatter: Standardizes table formatting
    2. MarkdownImageBase64: Extracts and uploads base64 images

    The pipeline ensures that content flows through each parser in sequence,
    with each stage's output becoming the next stage's input.
    """

    _parser_cls = (MarkdownTableFormatter, MarkdownImageBase64)


if __name__ == "__main__":
    # Example usage and testing
    logging.basicConfig(level=logging.DEBUG)

    # Test the complete MarkdownParser pipeline
    your_content = "test![](data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAMgA)test"
    parser = MarkdownParser()

    # Parse content and display results
    document = parser.parse_into_text(your_content.encode())
    logger.info(document.content)
    logger.info(f"Images: {len(document.images)}, name: {document.images.keys()}")

    # Run individual utility tests
    MarkdownImageUtil._self_test()
    MarkdownTableUtil._self_test()
