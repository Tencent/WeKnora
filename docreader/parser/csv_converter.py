"""Keep CSV field boundaries intact in MarkItDown's Markdown tables."""

import csv
import io

from charset_normalizer import from_bytes
from markitdown import DocumentConverterResult
from markitdown.converters import CsvConverter


def _escape_cell(value: str) -> str:
    return (
        value.replace("\\", "\\\\")
        .replace("|", "\\|")
        .replace("\r\n", "<br />")
        .replace("\n", "<br />")
        .replace("\r", "<br />")
    )


class EscapedCSVConverter(CsvConverter):
    def convert(self, file_stream, stream_info, **kwargs):
        # Keep MarkItDown's charset selection and header-width policy. Escape
        # individual parsed fields before joining them into Markdown rows.
        data = file_stream.read()
        content = (
            data.decode(stream_info.charset)
            if stream_info.charset
            else str(from_bytes(data).best())
        )
        rows = csv.reader(io.StringIO(content))
        header = next((row for row in rows if row), None)
        if header is None:
            return DocumentConverterResult(markdown="")
        width = len(header)
        output = [
            "| " + " | ".join(_escape_cell(c) for c in header) + " |",
            "| " + " | ".join(["---"] * width) + " |",
        ]
        for row in rows:
            cells = row[:width] + [""] * max(0, width - len(row))
            output.append("| " + " | ".join(_escape_cell(c) for c in cells) + " |")
        return DocumentConverterResult(markdown="\n".join(output))
