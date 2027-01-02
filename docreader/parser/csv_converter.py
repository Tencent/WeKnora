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


def _read_rows(content: str) -> list[list[str]]:
    try:
        return list(csv.reader(io.StringIO(content)))
    except csv.Error as error:
        # The C engine truncates fields at NUL. Leave those inputs and other
        # CSV errors on the existing failure path.
        if (
            not str(error).startswith("field larger than field limit")
            or "\x00" in content
        ):
            raise

    # A long ticket or article can exceed Python's per-field limit. Retry
    # only this file without changing csv.field_size_limit for other workers.
    import pandas as pd

    frame = pd.read_csv(
        io.StringIO(content),
        engine="c",
        header=None,
        dtype=str,
        na_filter=False,
        skip_blank_lines=False,
        # Select all columns defined by the first row, ignoring surplus cells.
        usecols=lambda _: True,
    )
    return frame.to_numpy().tolist()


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
        rows = _read_rows(content)
        if not rows:
            return DocumentConverterResult(markdown="")
        width = len(rows[0])
        output = [
            "| " + " | ".join(_escape_cell(c) for c in rows[0]) + " |",
            "| " + " | ".join(["---"] * width) + " |",
        ]
        for row in rows[1:]:
            cells = row[:width] + [""] * max(0, width - len(row))
            output.append("| " + " | ".join(_escape_cell(c) for c in cells) + " |")
        return DocumentConverterResult(markdown="\n".join(output))
