import unittest
from io import BytesIO

from pptx import Presentation
from pptx.util import Inches

from docreader.parser.parser import Parser


def _deck(rows, merges=()):
    prs = Presentation()
    slide = prs.slides.add_slide(prs.slide_layouts[5])
    slide.shapes.title.text = "Pricing"
    table = slide.shapes.add_table(
        len(rows), len(rows[0]), Inches(0.5), Inches(1.5), Inches(8), Inches(2)
    ).table
    # Write after merging so a covered cell can retain hidden text.
    for start, end in merges:
        table.cell(*start).merge(table.cell(*end))
    for r, row in enumerate(rows):
        for c, value in enumerate(row):
            table.cell(r, c).text = value
    buf = BytesIO()
    prs.save(buf)
    return buf.getvalue()


class PPTXTableCellTests(unittest.TestCase):
    def test_merged_plan_applies_to_each_price_but_not_an_unmerged_blank(self):
        data = _deck(
            [
                ["Plan", "Term", "Price"],
                ["Pro | Team", "Monthly", "10"],
                ["", "Yearly", "100"],
                ["", "Setup", "20"],
            ],
            merges=[((1, 0), (2, 0))],
        )
        content = Parser().parse_file("pricing.pptx", "pptx", data).content
        self.assertIn(
            "| Pro \\| Team | Monthly | 10 |\n"
            "| Pro \\| Team | Yearly | 100 |\n"
            "|  | Setup | 20 |",
            content,
        )

    def test_covered_cell_text_is_not_indexed_as_a_separate_plan(self):
        data = _deck(
            [["Plan", "Term"], ["Pro", "Monthly"], ["Retired", "Yearly"]],
            merges=[((1, 0), (2, 0))],
        )
        content = Parser().parse_file("plans.pptx", "pptx", data).content
        self.assertNotIn("Retired", content)
        self.assertIn("| Pro | Yearly |", content)

    def test_merged_session_covers_both_rooms_and_time_slots(self):
        data = _deck(
            [
                ["Time", "Room A", "Room B", "Room C"],
                ["09:00", "Keynote", "", "Workshop"],
                ["09:30", "", "", "Break"],
                ["10:00", "Panel", "Lab", ""],
            ],
            merges=[((1, 1), (2, 2))],
        )
        content = Parser().parse_file("schedule.pptx", "pptx", data).content
        self.assertIn(
            "| 09:00 | Keynote | Keynote | Workshop |\n"
            "| 09:30 | Keynote | Keynote | Break |\n"
            "| 10:00 | Panel | Lab |  |",
            content,
        )

    def test_pipe_and_multiline_cells_stay_in_one_column_and_row(self):
        data = _deck(
            [
                ["Plan", "Price | Currency", "Notes"],
                ["Basic", "10 | USD", "line one\nline two"],
            ]
        )
        content = Parser().parse_file("deck.pptx", "pptx", data).content
        self.assertIn(
            "| Plan | Price \\| Currency | Notes |\n| --- | --- | --- |\n"
            "| Basic | 10 \\| USD | line one<br />line two |",
            content,
        )
        self.assertIn("# Pricing", content)

    def test_plain_table_is_unchanged(self):
        content = Parser().parse_file(
            "deck.pptx", "pptx", _deck([["A", "B"], ["x", "2"]])
        ).content
        self.assertIn("| A | B |\n| --- | --- |\n| x | 2 |", content)


if __name__ == "__main__":
    unittest.main()
