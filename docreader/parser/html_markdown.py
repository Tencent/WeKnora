"""Markdown conversion shared by HTML-based document readers."""

import re

from markdownify import MarkdownConverter


class DocumentMarkdownConverter(MarkdownConverter):
    def convert_pre(self, el, text, *args, **kwargs):
        if "```" not in text:
            return super().convert_pre(el, text, *args, **kwargs)

        # A literal closing fence in a tutorial must stay inside the example.
        longest = max(len(run) for run in re.findall(r"`{3,}", text))
        fence = "`" * (longest + 1)
        code = text.strip("\n")
        return f"\n\n{fence}\n{code}\n{fence}\n\n"


def markdownify(html: str, **options) -> str:
    return DocumentMarkdownConverter(**options).convert(html)
