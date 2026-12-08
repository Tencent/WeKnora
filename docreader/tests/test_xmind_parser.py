import io
import json
import unittest
import zipfile
from unittest.mock import patch

from docreader.parser.xmind_parser import XMindParser


def _xmind_zip(entries: dict[str, bytes | str]) -> bytes:
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        for name, value in entries.items():
            payload = value.encode("utf-8") if isinstance(value, str) else value
            archive.writestr(name, payload)
    return buffer.getvalue()


def _modern_xmind_bytes(sheets: list[dict]) -> bytes:
    return _xmind_zip({"content.json": json.dumps(sheets, ensure_ascii=False)})


def _classic_xmind_bytes(xml: str) -> bytes:
    return _xmind_zip({"content.xml": xml})


def _mark_entry_encrypted(payload: bytes) -> bytes:
    marked = bytearray(payload)
    local_header = marked.index(b"PK\x03\x04")
    central_header = marked.index(b"PK\x01\x02")
    for offset in (local_header + 6, central_header + 8):
        flags = int.from_bytes(marked[offset : offset + 2], "little") | 0x1
        marked[offset : offset + 2] = flags.to_bytes(2, "little")
    return bytes(marked)


class XMindParserUntitledNotesTests(unittest.TestCase):
    def test_preserves_notes_without_topic_titles(self):
        for title in (None, "", " \t "):
            for nested in (False, True):
                with self.subTest(title=title, nested=nested):
                    topic = {
                        "id": "note-topic",
                        "notes": {"plain": {"content": "First line\n\nLast line"}},
                        "children": {"attached": [{"id": "child", "title": "Child"}]},
                    }
                    if title is not None:
                        topic["title"] = title
                    root = (
                        {
                            "id": "root", "title": "Root",
                            "children": {"attached": [topic]},
                        }
                        if nested else topic
                    )
                    title_xml = "" if title is None else f"<title>{title}</title>"
                    topic_xml = (
                        f'<topic id="note-topic">{title_xml}'
                        "<notes><plain>First line\n\nLast line</plain></notes>"
                        '<children><topics type="attached">'
                        '<topic id="child"><title>Child</title></topic>'
                        "</topics></children></topic>"
                    )
                    root_xml = (
                        '<topic id="root"><title>Root</title><children><topics type="attached">'
                        + topic_xml + "</topics></children></topic>"
                        if nested else topic_xml
                    )
                    archives = (
                        _modern_xmind_bytes([
                            {"id": "sheet", "title": "Outline", "rootTopic": root}
                        ]),
                        _classic_xmind_bytes(
                            '<xmap-content xmlns="urn:xmind:xmap:xmlns:content:2.0">'
                            '<sheet id="sheet"><title>Outline</title>' + root_xml
                            + "</sheet></xmap-content>"
                        ),
                    )
                    indent = "  " if nested else ""
                    expected = "# Outline\n\n" + ("- Root\n" if nested else "")
                    expected += (
                        f"{indent}> First line\n{indent}>\n"
                        f"{indent}> Last line\n{indent}- Child"
                    )
                    for content_format, archive in zip(("json", "xml"), archives):
                        with self.subTest(content_format=content_format):
                            document = XMindParser(file_name="notes.xmind").parse(archive)
                            self.assertEqual(expected, document.content)
                            self.assertEqual(1, document.metadata["note_count"])
                            self.assertEqual(
                                2 if nested else 1, document.metadata["topic_count"]
                            )
                            self.assertEqual(1, document.metadata["sheet_count"])

    def test_note_only_sheet_is_renderable(self):
        for archive in (
            _modern_xmind_bytes([{
                "id": "sheet", "title": "Notes",
                "rootTopic": {
                    "id": "root",
                    "notes": {"plain": {"content": "Keep this evidence"}},
                },
            }]),
            _classic_xmind_bytes(
                '<xmap-content><sheet><title>Notes</title><topic>'
                '<notes><plain>Keep this evidence</plain></notes>'
                '</topic></sheet></xmap-content>'
            ),
        ):
            document = XMindParser(file_name="notes.xmind").parse(archive)
            self.assertEqual("# Notes\n\n> Keep this evidence", document.content)
            self.assertEqual(0, document.metadata["topic_count"])
            self.assertEqual(1, document.metadata["note_count"])
            self.assertEqual(1, document.metadata["sheet_count"])


class XMindParserModernTests(unittest.TestCase):
    def test_formatted_notes_preserve_paragraphs_and_link_text(self):
        formatted = {"content": {"paragraphs": [
            {"spans": [{"text": "See "}, {"href": "https://example.com/", "spans": [
                {"text": "the "}, {"text": "plan"},
            ]}, {"text": "."}]},
            {"spans": []},
            {"spans": [{"image": "xap:resources/chart.png"}, {"text": "Next step"}]},
        ]}}
        for plain, expected in ((None, "See the plan.\n  >\n  > Next step"), ("Summary", "Summary")):
            with self.subTest(plain=plain):
                notes = {"html": formatted}
                if plain is not None:
                    notes["plain"] = {"content": plain}
                content = _modern_xmind_bytes([{"id": "s", "title": "Map", "rootTopic": {
                    "id": "r", "title": "Root", "notes": notes,
                }}])
                document = XMindParser().parse(content)
                self.assertEqual(document.content, f"# Map\n\n- Root\n  > {expected}")
                self.assertEqual(document.metadata["note_count"], 1)

    def test_preserves_all_json_topic_groups_matching_classic_archive(self):
        # The official XMind topic schema defines attached, detached, summary,
        # and callout arrays of recursive topics. Every fixture topic has the
        # schema-required id; both supported archive formats carry this outline.
        # https://github.com/xmindltd/xmind-model/blob/master/schemas/topic.json
        groups = {
            "attached": [
                {
                    "id": "main",
                    "title": "Main branch",
                    "notes": {"plain": {"content": "Main note"}},
                    "children": {
                        "attached": [{"id": "main-task", "title": "Main task"}]
                    },
                }
            ],
            "detached": [
                {
                    "id": "idea",
                    "title": "Independent idea",
                    "notes": {"plain": {"content": "Detached note"}},
                    "children": {
                        "summary": [
                            {"id": "decision", "title": "Detached decision"}
                        ]
                    },
                }
            ],
            "summary": [
                {
                    "id": "summary",
                    "title": "Overall decision",
                    "notes": {"plain": {"content": "Summary note"}},
                    "children": {
                        "callout": [{"id": "detail", "title": "Summary detail"}]
                    },
                }
            ],
            "callout": [
                {
                    "id": "reminder",
                    "title": "Reminder",
                    "notes": {"plain": {"content": "Callout note"}},
                    "children": {
                        "detached": [{"id": "related", "title": "Related detail"}]
                    },
                }
            ],
        }
        modern = _modern_xmind_bytes(
            [
                {
                    "id": "sheet",
                    "title": "Plan",
                    "rootTopic": {
                        "id": "root",
                        "title": "Plan & Delivery",
                        "notes": {"plain": {"content": "Root note"}},
                        "children": groups,
                    },
                }
            ]
        )
        classic = _classic_xmind_bytes(
            """<xmap-content xmlns="urn:xmind:xmap:xmlns:content:2.0">
<sheet id="sheet"><title>Plan</title><topic id="root">
<title>Plan &amp; Delivery</title><notes><plain>Root note</plain></notes>
<children>
<topics type="attached"><topic id="main"><title>Main branch</title>
<notes><plain>Main note</plain></notes><children><topics type="attached">
<topic id="main-task"><title>Main task</title></topic>
</topics></children></topic></topics>
<topics type="detached"><topic id="idea"><title>Independent idea</title>
<notes><plain>Detached note</plain></notes><children><topics type="summary">
<topic id="decision"><title>Detached decision</title></topic>
</topics></children></topic></topics>
<topics type="summary"><topic id="summary"><title>Overall decision</title>
<notes><plain>Summary note</plain></notes><children><topics type="callout">
<topic id="detail"><title>Summary detail</title></topic>
</topics></children></topic></topics>
<topics type="callout"><topic id="reminder"><title>Reminder</title>
<notes><plain>Callout note</plain></notes><children><topics type="detached">
<topic id="related"><title>Related detail</title></topic>
</topics></children></topic></topics>
</children></topic></sheet></xmap-content>"""
        )
        expected = (
            "# Plan\n\n"
            "- Plan & Delivery\n"
            "  > Root note\n"
            "  - Main branch\n"
            "    > Main note\n"
            "    - Main task\n"
            "  - Independent idea\n"
            "    > Detached note\n"
            "    - Detached decision\n"
            "  - Overall decision\n"
            "    > Summary note\n"
            "    - Summary detail\n"
            "  - Reminder\n"
            "    > Callout note\n"
            "    - Related detail"
        )

        for source_format, payload in (("json", modern), ("xml", classic)):
            with self.subTest(source_format=source_format):
                document = XMindParser(file_name="plan.xmind").parse(payload)
                self.assertEqual(expected, document.content)
                self.assertEqual(
                    source_format, document.metadata["xmind_content_format"]
                )
                self.assertEqual(1, document.metadata["sheet_count"])
                self.assertEqual(9, document.metadata["topic_count"])
                self.assertEqual(5, document.metadata["note_count"])

    def test_promotes_each_nonattached_group_from_blank_root(self):
        for group_name in ("detached", "summary", "callout"):
            with self.subTest(group_name=group_name):
                payload = _modern_xmind_bytes(
                    [
                        {
                            "id": "sheet",
                            "title": "Outline",
                            "rootTopic": {
                                "id": "root",
                                "title": " ",
                                "children": {
                                    group_name: [
                                        {
                                            "id": "visible",
                                            "title": "Visible",
                                            "notes": {
                                                "plain": {"content": "Retained note"}
                                            },
                                            "children": {
                                                "attached": [
                                                    {"id": "nested", "title": "Nested"}
                                                ]
                                            },
                                        }
                                    ]
                                },
                            },
                        }
                    ]
                )
                document = XMindParser(file_name="outline.xmind").parse(payload)
                self.assertEqual(
                    "# Outline\n\n- Visible\n  > Retained note\n  - Nested",
                    document.content,
                )
                self.assertEqual(2, document.metadata["topic_count"])
                self.assertEqual(1, document.metadata["note_count"])

    def test_finds_content_without_enumerating_unrelated_entries(self):
        payload = _xmind_zip(
            {
                "attachments/preview.png": b"preview",
                "content.json": json.dumps(
                    [{"title": "Outline", "rootTopic": {"title": "Root"}}]
                ),
            }
        )

        with patch.object(
            zipfile.ZipFile,
            "namelist",
            side_effect=AssertionError("archive entries must not be enumerated"),
        ):
            document = XMindParser().parse_into_text(payload)

        self.assertEqual("# Outline\n\n- Root", document.content)

    def test_parses_topic_hierarchy_and_plain_notes(self):
        payload = _modern_xmind_bytes(
            [
                {
                    "title": "Launch Plan",
                    "rootTopic": {
                        "title": "Release",
                        "notes": {"plain": {"content": "Coordinate teams"}},
                        "children": {
                            "attached": [
                                {
                                    "title": "Backend",
                                    "children": {
                                        "attached": [{"title": "API freeze"}]
                                    },
                                }
                            ]
                        },
                    },
                }
            ]
        )

        document = XMindParser(file_name="launch.xmind").parse_into_text(payload)

        self.assertEqual(
            "# Launch Plan\n\n"
            "- Release\n"
            "  > Coordinate teams\n"
            "  - Backend\n"
            "    - API freeze",
            document.content,
        )
        self.assertEqual(document.metadata["source_format"], "xmind")
        self.assertEqual(document.metadata["xmind_content_format"], "json")
        self.assertEqual(document.metadata["sheet_count"], 1)
        self.assertEqual(document.metadata["topic_count"], 3)
        self.assertEqual(document.metadata["note_count"], 1)
        self.assertEqual(document.metadata["file_size"], len(payload))

    def test_renders_multiple_sheets_with_fallback_title(self):
        payload = _modern_xmind_bytes(
            [
                {"title": "One", "rootTopic": {"title": "Alpha"}},
                {"title": "  ", "rootTopic": {"title": "Beta"}},
            ]
        )

        document = XMindParser().parse_into_text(payload)

        self.assertEqual(
            "# One\n\n- Alpha\n\n---\n\n# Sheet 2\n\n- Beta",
            document.content,
        )
        self.assertEqual(document.metadata["sheet_count"], 2)
        self.assertEqual(document.metadata["topic_count"], 2)

    def test_promotes_children_of_blank_topic(self):
        payload = _modern_xmind_bytes(
            [
                {
                    "title": "Outline",
                    "rootTopic": {
                        "title": "  ",
                        "children": {
                            "attached": [
                                {
                                    "title": "Visible",
                                    "children": {
                                        "attached": [{"title": "Nested"}]
                                    },
                                }
                            ]
                        },
                    },
                }
            ]
        )

        document = XMindParser().parse_into_text(payload)

        self.assertEqual("# Outline\n\n- Visible\n  - Nested", document.content)
        self.assertEqual(document.metadata["topic_count"], 2)

    def test_renders_multiline_note_as_blockquotes(self):
        payload = _modern_xmind_bytes(
            [
                {
                    "title": "Notes",
                    "rootTopic": {
                        "title": "Root",
                        "notes": {
                            "plain": {"content": " First line \n\n Second line "}
                        },
                    },
                }
            ]
        )

        document = XMindParser().parse_into_text(payload)

        self.assertEqual(
            "# Notes\n\n- Root\n  > First line\n  >\n  > Second line",
            document.content,
        )


class XMindParserClassicTests(unittest.TestCase):
    def test_parses_namespaced_xml_hierarchy_and_notes(self):
        payload = _classic_xmind_bytes(
            """<?xml version="1.0" encoding="UTF-8"?>
<xmap-content xmlns="urn:xmind:xmap:xmlns:content:2.0">
  <sheet>
    <title>Architecture</title>
    <topic>
      <title>Platform</title>
      <notes><plain>Owns ingress</plain></notes>
      <children>
        <topics type="attached">
          <topic><title>Gateway</title></topic>
        </topics>
      </children>
    </topic>
  </sheet>
</xmap-content>
"""
        )

        document = XMindParser().parse_into_text(payload)

        self.assertEqual(
            "# Architecture\n\n- Platform\n  > Owns ingress\n  - Gateway",
            document.content,
        )
        self.assertEqual(document.metadata["xmind_content_format"], "xml")
        self.assertEqual(document.metadata["sheet_count"], 1)
        self.assertEqual(document.metadata["topic_count"], 2)
        self.assertEqual(document.metadata["note_count"], 1)

    def test_prefers_content_json_when_both_entries_exist(self):
        xml = """<xmap-content><sheet><title>XML</title>
<topic><title>XML topic</title></topic></sheet></xmap-content>"""
        json_content = json.dumps(
            [{"title": "JSON", "rootTopic": {"title": "JSON topic"}}]
        )
        payload = _xmind_zip(
            {"content.xml": xml, "content.json": json_content}
        )

        document = XMindParser().parse_into_text(payload)

        self.assertEqual("# JSON\n\n- JSON topic", document.content)
        self.assertEqual(document.metadata["xmind_content_format"], "json")


class XMindParserValidationTests(unittest.TestCase):
    def test_rejects_invalid_zip(self):
        with self.assertRaises(ValueError) as context:
            XMindParser().parse_into_text(b"not a ZIP archive")

        self.assertEqual(str(context.exception), "invalid XMind archive")

    def test_rejects_archive_without_supported_content(self):
        payload = _xmind_zip({"manifest.json": "{}"})

        with self.assertRaises(ValueError) as context:
            XMindParser().parse_into_text(payload)

        self.assertEqual(
            str(context.exception),
            "XMind archive is missing content.json or content.xml",
        )

    def test_rejects_malformed_json(self):
        payload = _xmind_zip({"content.json": "{"})

        with self.assertRaises(ValueError) as context:
            XMindParser().parse_into_text(payload)

        self.assertEqual(str(context.exception), "invalid XMind content.json")

    def test_rejects_malformed_xml(self):
        payload = _classic_xmind_bytes("<xmap-content>")

        with self.assertRaises(ValueError) as context:
            XMindParser().parse_into_text(payload)

        self.assertEqual(str(context.exception), "invalid XMind content.xml")

    def test_rejects_archive_without_renderable_topics(self):
        payload = _modern_xmind_bytes(
            [{"title": "Empty", "rootTopic": {"title": " "}}]
        )

        with self.assertRaises(ValueError) as context:
            XMindParser().parse_into_text(payload)

        self.assertEqual(
            str(context.exception),
            "XMind archive contains no renderable topics",
        )

    def test_rejects_content_entry_over_limit(self):
        payload = _xmind_zip({"content.json": "12345"})

        with patch("docreader.parser.xmind_parser.MAX_CONTENT_BYTES", 4):
            with self.assertRaises(ValueError) as context:
                XMindParser().parse_into_text(payload)

        self.assertEqual(
            str(context.exception),
            "XMind content entry exceeds the 32 MiB limit",
        )

    def test_rejects_encrypted_content_entry(self):
        payload = _mark_entry_encrypted(
            _xmind_zip({"content.json": "[]"})
        )

        with self.assertRaises(ValueError) as context:
            XMindParser().parse_into_text(payload)

        self.assertEqual(
            str(context.exception),
            "encrypted XMind content is not supported",
        )


if __name__ == "__main__":
    unittest.main()
