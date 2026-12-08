# Copyright 2026 Canonical Ltd.
# Licensed under the AGPLv3, see LICENCE file for details.

import runpy
import tempfile
import unittest
from pathlib import Path


# The comparison script is also a standalone CLI with a hyphenated filename.
diagrams = runpy.run_path(str(Path(__file__).with_name("check-ggarch-diagrams.py")))


class DirectiveTests(unittest.TestCase):
    def setUp(self):
        work = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.docs, self.source = work / "docs", work / "source"
        self.docs.mkdir()
        self.source.mkdir()
        (self.docs / "conf.py").write_text("exclude_patterns = ['excluded/**']\n")

    def test_extracts_themes_and_repeated_views_from_real_fences(self):
        (self.docs / "juju.ggarch").write_text("model to be copied\n")
        (self.docs / "excluded").mkdir()
        (self.docs / "excluded/example.md").write_text("```{ggarch}\n```\n")
        (self.docs / "article.md").write_text(
            "```{ggarch}\n:file: juju.ggarch\n:view: First\n```\n\n"
            ":::{ggarch}\n:file: juju.ggarch\n:slides: Second | First\n:::\n"
        )
        figures = diagrams["extract_directives"](self.docs, self.source)
        self.assertEqual(
            {page.name: [(k.view, k.occurrence, k.theme) for k in keys] for page, keys in figures.items()},
            {
                "article-ggarch-1": [("First", 1, "light"), ("First", 1, "dark")],
                "article-ggarch-2": [
                    ("Second", 1, "light"), ("Second", 1, "dark"),
                    ("First", 2, "light"), ("First", 2, "dark"),
                ],
            },
        )
        self.assertEqual((self.source / "juju.ggarch").read_text(), "model to be copied\n")

    def test_rejects_missing_or_empty_view_names(self):
        for options in ("", ":view: \n", ":slides: One | | Three\n"):
            with self.subTest(options=options):
                (self.docs / "article.md").write_text(f"```{{ggarch}}\n{options}```\n")
                with self.assertRaisesRegex(ValueError, "expected a named ggarch view"):
                    diagrams["extract_directives"](self.docs, self.source)

    def test_rejects_empty_corpus(self):
        (self.docs / "article.md").write_text("No diagrams here.\n")
        with self.assertRaisesRegex(ValueError, "no ggarch directives found"):
            diagrams["extract_directives"](self.docs, self.source)


class ComparisonTests(unittest.TestCase):
    def setUp(self):
        self.work = Path(self.enterContext(tempfile.TemporaryDirectory()))

    def figure(self, view, theme):
        return diagrams["Figure"]("article.md", view, 1, theme)

    def test_rejects_misordered_light_and_dark_images(self):
        (self.work / "article.html").write_text(
            '<div class="only-dark"><img class="ggarch-img" src="dark.svg"></div>'
            '<div class="only-light"><img class="ggarch-img" src="light.svg"></div>'
        )
        with self.assertRaisesRegex(ValueError, "missing or misordered diagram output"):
            diagrams["read_images"](
                self.work, {Path("article"): [self.figure("View", theme) for theme in ("light", "dark")]}
            )

    def test_reports_added_and_removed_figures_not_byte_only_changes(self):
        svg = b'<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="30" height="30"/></svg>'
        before, after = {}, {}
        for theme in ("light", "dark"):
            before[self.figure("Removed view", theme)] = svg
            after[self.figure("Added view", theme)] = svg
            before[self.figure("Unchanged view", theme)] = svg
            after[self.figure("Unchanged view", theme)] = svg.replace(b"</svg>", b"<!-- metadata --></svg>")
        report = self.work / "report"
        diagrams["compare"](before, after, report)
        summary = (report / "summary.md").read_text()
        for theme in ("light", "dark"):
            self.assertIn(f"**Added:** article.md — Added view [{theme}]", summary)
            self.assertIn(f"**Removed:** article.md — Removed view [{theme}]", summary)
        self.assertNotIn("Unchanged view", summary)
        self.assertEqual(len(list(report.glob("*.png"))), 4)
