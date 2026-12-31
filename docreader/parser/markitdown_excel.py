"""Preserve literal Excel cell text in MarkItDown's per-sheet tables."""

import pandas as pd
from markitdown import DocumentConverterResult
from markitdown.converters import XlsConverter, XlsxConverter


def _convert_sheets(file_stream, engine, html_converter, **kwargs):
    # Keep MarkItDown's first-row headers and HTML rendering, but match the
    # builtin Excel parser's cell typing. Otherwise pandas can collapse distinct
    # SKUs like "00123" and "123", and replace literal "N/A" with NaN.
    sheets = pd.read_excel(
        file_stream, sheet_name=None, engine=engine, dtype=object, keep_default_na=False
    )
    sections = []
    for name, frame in sheets.items():
        # Restore native date and duration formatting without parsing strings.
        frame = frame.infer_objects()
        table = html_converter.convert_string(frame.to_html(index=False), **kwargs)
        sections.append(f"## {name}\n{table.markdown.strip()}")
    return DocumentConverterResult(markdown="\n\n".join(sections).strip())


class LiteralXlsxConverter(XlsxConverter):
    def convert(self, file_stream, stream_info, **kwargs):
        return _convert_sheets(file_stream, "openpyxl", self._html_converter, **kwargs)


class LiteralXlsConverter(XlsConverter):
    def convert(self, file_stream, stream_info, **kwargs):
        return _convert_sheets(file_stream, "xlrd", self._html_converter, **kwargs)
