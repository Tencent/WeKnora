"""Degenerate whitespace glyphs must stay inside their visual line (#7120)."""

import unittest
from types import SimpleNamespace

from docreader.parser.pdf_parser import _chars_to_layout_markdown, _page_chars


class _FakeTextPage:
    """Textpage double built from ``(char, tight_box, loose_box)`` triples."""

    def __init__(self, glyphs):
        self.glyphs = glyphs

    def count_chars(self):
        return len(self.glyphs)

    def get_charbox(self, index, **kwargs):
        tight, loose = self.glyphs[index][1], self.glyphs[index][2]
        return loose if kwargs.get("loose") else tight

    def get_text_range(self, index, length=1):
        return self.glyphs[index][0]


def _fake_page(width=600.0, height=800.0):
    return SimpleNamespace(
        get_size=lambda: (width, height),
        get_objects=lambda: [],
    )


def _fake_raw():
    return SimpleNamespace(FPDF_PAGEOBJ_TEXT=1)


def _glyph(ch, ax0, ax1, y0, y1, ink=None):
    if ink is None:
        ink = (ax0, y0, ax1, y1)
    return (ch, ink, (ax0, y0, ax1, y1))


def _point_glyph(ch, x, y):
    return (ch, (x, y, x, y), (x, y, x, y))


class DegenerateSpaceGlyphTest(unittest.TestCase):
    def _mixed_heading_page(self):
        # "测试样本 B 第 1 页": one-space gaps stay below the CJK-raised
        # advance-box threshold, so only the real space glyphs restore spaces.
        return _FakeTextPage(
            [
                _glyph("测", 50.00, 76.00, 700.0, 726.0, ink=(51.0, 702.0, 75.0, 724.0)),
                _glyph("试", 76.00, 102.00, 700.0, 726.0, ink=(77.0, 702.0, 101.0, 724.0)),
                _glyph("样", 102.00, 128.00, 700.0, 726.0, ink=(103.0, 702.0, 127.0, 724.0)),
                _glyph("本", 128.00, 154.00, 700.0, 726.0, ink=(129.0, 702.0, 153.0, 724.0)),
                _point_glyph(" ", 158.00, 690.0),
                _glyph("B", 161.22, 179.22, 700.0, 726.0, ink=(162.5, 703.0, 178.0, 724.0)),
                _point_glyph(" ", 165.00, 690.0),
                _glyph("第", 186.44, 212.44, 700.0, 726.0, ink=(187.5, 702.0, 211.5, 724.0)),
                _point_glyph(" ", 190.00, 690.0),
                _glyph("1", 219.66, 233.66, 700.0, 726.0, ink=(221.5, 703.0, 232.0, 724.0)),
                _point_glyph(" ", 222.00, 690.0),
                _glyph("页", 240.88, 266.88, 700.0, 726.0, ink=(241.9, 702.0, 265.9, 724.0)),
            ]
        )

    def test_zero_box_space_keeps_its_place_in_a_mixed_line(self):
        chars, width = _page_chars(
            self._mixed_heading_page(), _fake_page(), _fake_raw()
        )
        spaces = [c for c in chars if c["ch"] == " "]
        self.assertEqual(len(spaces), 4)
        for space in spaces:
            self.assertGreater(space["y1"] - space["y0"], 1.0)
            self.assertEqual(space["x0"], space["x1"])
            self.assertEqual(space["ax0"], space["ax1"])
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertIn("测试样本 B 第 1 页", md)
        self.assertNotIn("测试样本B第1页", md)

    def test_pinned_space_does_not_sort_past_the_next_glyph(self):
        glyphs = [
            _glyph("A", 100.00, 120.00, 700.0, 726.0, ink=(101.0, 702.0, 119.0, 724.0)),
            _point_glyph(" ", 200.00, 690.0),
            _glyph("B", 127.22, 145.22, 700.0, 726.0, ink=(128.0, 702.0, 144.0, 724.0)),
        ]
        chars, width = _page_chars(_FakeTextPage(glyphs), _fake_page(), _fake_raw())
        space = [c for c in chars if c["ch"] == " "][0]
        self.assertEqual((space["x0"], space["x1"]), (120.0, 120.0))
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertIn("A B", md)
        self.assertNotIn("AB", md)

    def test_multiple_zero_box_spaces_do_not_split_the_line(self):
        glyphs = [
            _glyph("A", 100.00, 120.00, 700.0, 726.0),
            _point_glyph(" ", 200.00, 690.0),
            _point_glyph(" ", 201.00, 691.0),
            _glyph("B", 127.22, 145.22, 700.0, 726.0),
        ]
        chars, width = _page_chars(_FakeTextPage(glyphs), _fake_page(), _fake_raw())
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertIn("A B", md)

    def test_first_glyph_after_a_line_break_does_not_attach_upward(self):
        glyphs = [
            _glyph("A", 50.0, 70.0, 700.0, 726.0),
            _glyph("B", 70.0, 90.0, 700.0, 726.0),
            _glyph("C", 90.0, 110.0, 700.0, 726.0),
            ("\n", (0.0, 0.0, 0.0, 0.0), (0.0, 0.0, 0.0, 0.0)),
            _point_glyph(" ", 198.0, 600.0),
            _glyph("D", 200.0, 220.0, 600.0, 626.0),
            _glyph("E", 220.0, 240.0, 600.0, 626.0),
            _glyph("F", 240.0, 260.0, 600.0, 626.0),
        ]
        chars, width = _page_chars(_FakeTextPage(glyphs), _fake_page(), _fake_raw())
        space = [c for c in chars if c["ch"] == " "][0]
        self.assertEqual((space["x0"], space["x1"]), (198.0, 198.0))
        self.assertEqual((space["y0"], space["y1"]), (600.0, 600.0))
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertEqual(md.splitlines(), ["ABC", "DEF"])

    def test_normal_box_spaces_are_untouched(self):
        glyphs = [
            _glyph("H", 50.0, 64.4, 700.0, 726.0, ink=(51.0, 702.0, 63.4, 724.0)),
            _glyph("e", 64.4, 75.1, 700.0, 726.0, ink=(65.4, 702.0, 74.1, 724.0)),
            _glyph("l", 75.1, 80.6, 700.0, 726.0, ink=(76.1, 702.0, 79.6, 724.0)),
            _glyph("l", 80.6, 86.1, 700.0, 726.0, ink=(81.6, 702.0, 85.1, 724.0)),
            _glyph("o", 86.1, 97.0, 700.0, 726.0, ink=(87.1, 702.0, 96.0, 724.0)),
            _glyph(" ", 97.0, 104.8, 700.0, 726.0, ink=(99.0, 710.0, 102.0, 720.0)),
            _glyph("W", 104.8, 122.6, 700.0, 726.0, ink=(105.8, 702.0, 121.6, 724.0)),
            _glyph("o", 122.6, 133.5, 700.0, 726.0, ink=(123.6, 702.0, 132.5, 724.0)),
            _glyph("r", 133.5, 140.1, 700.0, 726.0, ink=(134.5, 702.0, 139.1, 724.0)),
            _glyph("l", 140.1, 145.6, 700.0, 726.0, ink=(141.1, 702.0, 144.6, 724.0)),
            _glyph("d", 145.6, 156.4, 700.0, 726.0, ink=(146.6, 702.0, 155.4, 724.0)),
        ]
        chars, width = _page_chars(_FakeTextPage(glyphs), _fake_page(), _fake_raw())
        space = [c for c in chars if c["ch"] == " "][0]
        self.assertEqual(
            (space["x0"], space["y0"], space["x1"], space["y1"]),
            (99.0, 700.0, 102.0, 726.0),
        )
        md = _chars_to_layout_markdown(chars, 26.0, width)
        self.assertIn("Hello World", md)


if __name__ == "__main__":
    unittest.main()
