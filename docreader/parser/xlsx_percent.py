"""Conservative Excel percentage display (upstream #4423 / #4997).

Only explicit supported number formats are rendered. A neighboring percentage
does not prove that an unformatted fraction is also a percentage.
"""

import os
import re
from decimal import Decimal, ROUND_HALF_UP, localcontext

PERCENT_AS_TEXT_ENV = "DOCREADER_XLSX_PERCENT_AS_TEXT"
_PERCENT_PATTERN = re.compile(
    r"(?P<sign>-?)(?P<open>\()?(?P<group>#,##)?0"
    r"(?:\.(?P<decimals>0+))?%(?P<close>\))?"
)
_FORMAT_COLOR = re.compile(
    r"\[(?:Black|Blue|Cyan|Green|Magenta|Red|White|Yellow|Color[0-9]+)\]", re.I
)


def percent_as_text_default() -> bool:
    return os.environ.get(PERCENT_AS_TEXT_ENV, "").strip().lower() in {
        "1", "true", "yes", "y", "on"
    }


def _percentage_number(value, decimals: int, grouping: str = "") -> str:
    # Excel rounds displayed ties away from zero, including negative values.
    with localcontext() as context:
        context.rounding = ROUND_HALF_UP
        context.prec = max(28, len(str(value)) + decimals + 4)
        amount = Decimal(str(value)) * 100
        return f"{amount:{grouping}.{decimals}f}"


def _format_percentage(value, number_format: str):
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        return None
    if not number_format or "%" not in number_format:
        return None
    cleaned = _FORMAT_COLOR.sub("", number_format)
    # Quoted/escaped signs, conditions, scaling and decorations need a full
    # format renderer. Keep their original value rather than invent a display.
    if any(char in cleaned for char in ('"', "\\", "_", "*", "[", "]")):
        return None
    sections = cleaned.split(";")
    if len(sections) > 4:
        return None
    section_index = 1 if value < 0 and len(sections) >= 2 else 0
    if value == 0 and len(sections) >= 3:
        section_index = 2
    match = _PERCENT_PATTERN.fullmatch(sections[section_index].strip())
    if not match or bool(match["open"]) != bool(match["close"]):
        return None
    decimals = len(match["decimals"] or "")
    amount = abs(value) if section_index == 1 else value
    grouping = "," if match["group"] else ""
    try:
        number = _percentage_number(amount, decimals, grouping)
        return f"{match['sign']}{match['open'] or ''}{number}%{match['close'] or ''}"
    except (TypeError, ValueError, OverflowError):
        return None
