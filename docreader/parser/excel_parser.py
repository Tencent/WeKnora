"""
Excel Parser Module

This module provides functionality to parse Excel files (.xlsx, .xls) into
structured Document objects with text content and chunks. It supports multiple
sheets and handles various Excel formats using pandas.
"""
import logging
import re
from io import BytesIO
from typing import Any, List

import pandas as pd

from docreader.models.document import Chunk, Document
from docreader.parser.base_parser import BaseParser
from docreader.parser.excel_convert import (
    convert_excel_to_xlsx_bytes,
    detect_excel_format,
    engine_for_format,
    normalize_excel_bytes,
)
from docreader.parser.xlsx_merge import fill_merged_cells_xlsx
from docreader.parser.xlsx_repair import (
    repair_xlsx_bytes,
    sanitize_xlsx_styles,
    strip_unreadable_ranges_xlsx,
)

logger = logging.getLogger(__name__)

# Pattern to detect Excel image function strings that should be excluded from
# parsed text content.  WPS uses =DISPIMG("ID",mode) to embed images in cells;
# when opened by other tools the formula may appear as plain text prefixed with
# "_xlfn." or "=".  Office 365 uses =_xlfn.IMAGE(url, ...) similarly.
# The _xlfn. prefix is optional — WPS may omit it (e.g. =DISPIMG("ID",1)).
_IMAGE_FUNC_RE = re.compile(
    r"^=?(_xlfn\.)?(DISPIMG|IMAGE)\(", re.IGNORECASE
)


def _is_image_function(value: object) -> bool:
    """Return True if *value* looks like an embedded-image function string."""
    if not isinstance(value, str):
        return False
    return _IMAGE_FUNC_RE.match(value) is not None


class ExcelParser(BaseParser):
    """Parser for Excel files (.xlsx, .xls).
    
    This parser extracts text content from Excel files by processing all sheets
    and converting each row into a structured text format. Each row becomes a
    separate chunk with key-value pairs.
    
    Features:
        - Supports multiple sheets in a single Excel file
        - Automatically removes completely empty rows
        - Converts each row to "column: value" format
        - Creates individual chunks for each row for better granularity
        
    Example:
        >>> parser = ExcelParser()
        >>> with open("data.xlsx", "rb") as f:
        ...     content = f.read()
        ...     document = parser.parse_into_text(content)
        >>> print(document.content)
        Name: John,Age: 30,City: NYC
        Name: Jane,Age: 25,City: LA
    """

    def __init__(
        self,
        file_name: str = "",
        file_type: str | None = None,
        xlsx_first_row_as_header: Any = False,
        xlsx_percent_as_text: Any = None,
        **kwargs: Any,
    ):
        super().__init__(file_name=file_name, file_type=file_type, **kwargs)
        self.xlsx_first_row_as_header = _parse_bool(xlsx_first_row_as_header)
        # Tri-state: None (or an empty value) keeps the deployment default from
        # DOCREADER_XLSX_PERCENT_AS_TEXT, an explicit value wins. Same
        # precedence as the pdf_force_scanned parser override.
        self.xlsx_percent_as_text = _parse_optional_bool(xlsx_percent_as_text)

    def parse_into_text(self, content: bytes) -> Document:
        """Parse Excel file bytes into a Document object.
        
        Args:
            content: Raw bytes of the Excel file
            
        Returns:
            Document: Parsed document containing:
                - content: Full text with all rows from all sheets
                - chunks: List of Chunk objects, one per row
                
        Note:
            - Empty rows (all NaN values) are automatically skipped
            - Each row is formatted as: "col1: val1,col2: val2,..."
            - Chunks maintain sequential ordering across all sheets
        """
        chunks: List[Chunk] = []
        text: List[str] = []
        source_blocks: List[dict] = []
        start, end = 0, 0

        with _open_excel_file(
            content,
            file_type=self.file_type,
            percent_as_text=self.xlsx_percent_as_text,
        ) as excel_file:
            # Process each sheet in the Excel file
            for excel_sheet_name in excel_file.sheet_names:
                df = _read_sheet_dataframe(
                    excel_file,
                    excel_sheet_name,
                    xlsx_first_row_as_header=self.xlsx_first_row_as_header,
                )
                # Process each row in the DataFrame. The index is the 0-based
                # sheet row (rows are read from row 1 and skipped rows keep
                # their labels), so index + 1 is the row number users see.
                for row_index, row in df.iterrows():
                    page_content = []
                    # Build key-value pairs for non-empty values. A blank cell is
                    # read as "" (see _read_sheet_dataframe), so an empty row has
                    # no pairs and is skipped below.
                    for k, v in row.items():
                        if pd.notna(v) and v != "" and not _is_image_function(v):
                            page_content.append(f"{k}: {v}")

                    # Skip rows with no valid content
                    if not page_content:
                        continue

                    # Format row as comma-separated key-value pairs
                    content_row = ",".join(page_content) + "\n"
                    end += len(content_row)
                    text.append(content_row)

                    # Create a chunk for this row with position tracking
                    chunks.append(
                        Chunk(content=content_row, seq=len(chunks), start=start, end=end)
                    )
                    try:
                        row_number = int(row_index) + 1
                    except (TypeError, ValueError):
                        row_number = 0
                    if row_number > 0:
                        source_blocks.append(
                            {
                                "start": start,
                                "end": end,
                                "locator": {
                                    "type": "sheet",
                                    "sheet": str(excel_sheet_name),
                                    "row_start": row_number,
                                    "row_end": row_number,
                                },
                            }
                        )
                    start = end

        # Combine all text and return as Document
        return Document(
            content="".join(text), chunks=chunks, source_blocks=source_blocks
        )


def _read_sheet_dataframe(
    excel_file: pd.ExcelFile,
    sheet_name: str,
    xlsx_first_row_as_header: bool = False,
) -> pd.DataFrame:
    """Read a worksheet into a DataFrame with stable column labels."""
    from openpyxl.utils import get_column_letter

    # Keep row 1 as data by default for both XLSX and legacy XLS. Users can
    # explicitly restore the historical behavior where row 1 supplies semantic
    # labels for every row.
    # keep_default_na=False: by default pandas reads a cell whose text is
    # "N/A", "NA", "NULL", "None", "NaN" or "n/a" as missing, and its pair is
    # dropped, though the cell says "not applicable" or "none". Blank cells are
    # then read as "", which parse_into_text skips like a missing value.
    # Preserve the cell types supplied by the engine. Column inference otherwise
    # turns text identifiers ("00123", "1e5") into numbers; iterrows can then
    # coerce a numeric row to floats and lose precision in long identifiers.
    df = excel_file.parse(
        sheet_name=sheet_name, header=None, keep_default_na=False, dtype=object
    )
    # pandas converts native Excel errors to NaN even with keep_default_na=False.
    # Blanks are already "", so sheets without missing values need no second pass.
    # Skip rows whose only non-empty cells are native errors (e.g. lookup
    # formulas filled down past the data) so they do not become noisy chunks.
    if excel_file.engine == "openpyxl" and df.isna().any(axis=None):
        sheet = excel_file.book[sheet_name]
        rows = sheet.iter_rows(max_row=len(df), max_col=len(df.columns))
        for r, row in enumerate(rows):
            if not any(
                pd.notna(v) and v != "" and not _is_image_function(v)
                for v in df.iloc[r]
            ):
                continue
            for c, cell in enumerate(row):
                if cell.data_type == "e" and pd.isna(df.iat[r, c]):
                    df.iat[r, c] = cell.value

    if xlsx_first_row_as_header and len(df.index) >= 2:
        df.columns = _stable_header_labels(df.iloc[0].tolist())
        return df.iloc[1:].copy()

    df.columns = [get_column_letter(idx + 1) for idx in range(len(df.columns))]
    return df


def _stable_header_labels(values: List[object]) -> List[str]:
    """Build non-empty, unique labels from an explicitly selected header row."""
    from openpyxl.utils import get_column_letter

    labels: List[str] = []
    used_labels: set[str] = set()
    counts: dict[str, int] = {}
    for index, value in enumerate(values, start=1):
        label = ""
        if pd.notna(value) and not _is_image_function(value):
            label = str(value).strip()
        if not label:
            label = get_column_letter(index)

        count = counts.get(label, 0) + 1
        unique_label = label if count == 1 else f"{label}_{count}"
        while unique_label in used_labels:
            count += 1
            unique_label = f"{label}_{count}"
        counts[label] = count
        used_labels.add(unique_label)
        labels.append(unique_label)
    return labels


def _parse_bool(value: Any) -> bool:
    if isinstance(value, bool):
        return value
    return str(value).strip().lower() in {"1", "true", "yes", "on"}


def _parse_optional_bool(value: Any) -> bool | None:
    """Parse a tri-state parser override; None keeps the deployment default."""
    if value is None:
        return None
    if isinstance(value, bool):
        return value
    text = str(value).strip().lower()
    if not text:
        return None
    return text in {"1", "true", "yes", "y", "on"}


def _prepare_xlsx_bytes(data: bytes, percent_as_text: bool | None = None) -> bytes:
    repaired = repair_xlsx_bytes(data)
    if repaired is not None:
        data = repaired
    readable = strip_unreadable_ranges_xlsx(data)
    if readable is not None:
        data = readable
    try:
        return fill_merged_cells_xlsx(data, percent_as_text=percent_as_text)
    except TypeError:
        # A non-conforming styles.xml (empty/malformed fills) makes openpyxl's
        # load_workbook raise before pandas ever sees the file (#3637).
        # sanitize_xlsx_styles returns None when the fills are clean, in which
        # case the TypeError has a different cause and must propagate.
        sanitized = sanitize_xlsx_styles(data)
        if sanitized is None:
            raise
        return fill_merged_cells_xlsx(sanitized, percent_as_text=percent_as_text)


def _open_excel_file(
    content: bytes,
    file_type: str | None = None,
    percent_as_text: bool | None = None,
) -> pd.ExcelFile:
    """Open an Excel workbook with explicit engine selection and fallbacks."""
    data = content
    converted_via_soffice = False

    while True:
        ext = detect_excel_format(data)
        if ext is None:
            if converted_via_soffice:
                raise ValueError(
                    "Excel file format cannot be determined, you must specify an engine manually."
                )
            try:
                data = normalize_excel_bytes(data, file_type=file_type)
            except ValueError as exc:
                raise ValueError(
                    "Excel file format cannot be determined, you must specify an engine manually."
                ) from exc
            converted_via_soffice = True
            continue

        if ext == "ods":
            converted = convert_excel_to_xlsx_bytes(data, suffix=".ods")
            if converted:
                data = converted
                continue

        engine = engine_for_format(ext)
        if ext == "xlsx":
            data = _prepare_xlsx_bytes(data, percent_as_text=percent_as_text)
            engine = "openpyxl"
        try:
            return pd.ExcelFile(BytesIO(data), engine=engine)
        except ImportError as exc:
            raise ValueError(
                f"Excel engine {engine!r} is not available for .{ext} files"
            ) from exc
        except KeyError as exc:
            if "sharedStrings.xml" not in str(exc) or engine != "openpyxl":
                raise
            repaired = repair_xlsx_bytes(data)
            if repaired is None:
                raise
            logger.info("Repaired XLSX sharedStrings packaging before parse")
            data = _prepare_xlsx_bytes(repaired, percent_as_text=percent_as_text)
            continue
        except ValueError as exc:
            if (
                converted_via_soffice
                or (
                    "cannot be determined" not in str(exc)
                    and (file_type or "").lstrip(".").lower() != "et"
                )
            ):
                raise
            try:
                data = normalize_excel_bytes(content, file_type=file_type)
            except ValueError:
                raise
            converted_via_soffice = True
            continue
        except Exception as exc:
            if converted_via_soffice or (file_type or "").lstrip(".").lower() != "et":
                raise
            converted = convert_excel_to_xlsx_bytes(content, suffix=".et")
            if not converted or detect_excel_format(converted) is None:
                raise exc
            data = converted
            converted_via_soffice = True
            continue


if __name__ == "__main__":
    # Example usage: Parse an Excel file and display results
    logging.basicConfig(level=logging.DEBUG)

    # Specify the path to your Excel file
    your_file = "/path/to/your/file.xlsx"
    parser = ExcelParser()
    
    # Read and parse the Excel file
    with open(your_file, "rb") as f:
        content = f.read()
        document = parser.parse_into_text(content)
        
        # Display the full document content
        logger.error(document.content)

        # Display the first chunk as an example
        for chunk in document.chunks:
            logger.error(chunk.content)
            break  # Only show the first chunk
