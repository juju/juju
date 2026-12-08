#!/usr/bin/env python3
"""Compare rendered ggarch figures between two Juju commits in a focused Sphinx build."""

import argparse
import ast
import base64
import os
import re
import shutil
import subprocess
import tempfile
import textwrap
import venv
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from html import escape
from html.parser import HTMLParser
from io import BytesIO
from pathlib import Path
from urllib.parse import unquote
from xml.etree import ElementTree

from PIL import Image, ImageChops
from playwright.sync_api import sync_playwright
from sphinx.util.matching import Matcher

REPO = Path(__file__).resolve().parents[2]
FENCE = re.compile(
    r"^[ \t]*(?P<fence>`{3,}|:{3,})\{ggarch\}[ \t]*\n"
    r"(?P<body>.*?)^[ \t]*(?P=fence)[ \t]*$",
    re.MULTILINE | re.DOTALL,
)
OPTION = re.compile(r"^[ \t]*:(file|view|slides|sequence):[ \t]*(.*?)\s*$", re.MULTILINE)
SVG_TEXT = ".//{http://www.w3.org/2000/svg}text"
WIDTH, HEIGHT = 760, 650


@dataclass(frozen=True, order=True)
class Figure:
    page: str
    view: str
    occurrence: int
    theme: str

    @property
    def label(self):
        occurrence = f" ({self.occurrence})" if self.occurrence > 1 else ""
        return f"{self.page} — {self.view}{occurrence} [{self.theme}]"


class FigureImages(HTMLParser):
    def __init__(self):
        super().__init__()
        self.images = []
        self.theme = None

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        classes = (attrs.get("class") or "").split()
        if tag == "div" and "only-light" in classes:
            self.theme = "light"
        elif tag == "div" and "only-dark" in classes:
            self.theme = "dark"
        elif tag == "img" and "ggarch-img" in classes:
            self.images.append((self.theme, attrs["src"]))


def requirements(docs):
    lines = (docs / "requirements.txt").read_text(encoding="utf-8").splitlines()
    return [next(line for line in lines if re.match(rf"{name}(?=[\s@\[<>=!~])", line))
            for name in ("ggarch", "myst-parser")]


def extract_directives(docs, source):
    # Use Juju's actual exclusions without executing the full site config.
    config = ast.parse((docs / "conf.py").read_text(encoding="utf-8"))
    exclusions = next(ast.literal_eval(stmt.value) for stmt in config.body
                      if isinstance(stmt, ast.Assign)
                      and any(isinstance(target, ast.Name) and target.id == "exclude_patterns"
                              for target in stmt.targets))
    excluded = Matcher(exclusions)
    pages = {}
    occurrences = Counter()
    for page in sorted(docs.rglob("*.md")):
        rel = page.relative_to(docs)
        if excluded(rel.as_posix()):
            continue
        contents = page.read_text(encoding="utf-8")
        for number, block in enumerate(FENCE.finditer(contents), 1):
            line = contents.count("\n", 0, block.start()) + 1
            location = f"{rel}:{line}"
            body = textwrap.dedent(block["body"])
            options = dict(OPTION.findall(body))
            if "file" in options:
                model = (page.parent / options["file"]).resolve()
                copy = source / model.relative_to(docs)
                if not copy.exists():
                    copy.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copyfile(model, copy)
            views = [name.strip() for name in
                     options.get("slides", options.get("view", options.get("sequence", ""))).split("|")]
            if not all(views):
                raise ValueError(f"{location}: expected a named ggarch view or slideshow")
            target = rel.with_name(f"{rel.stem}-ggarch-{number}.md")
            doc = source / target
            doc.parent.mkdir(parents=True, exist_ok=True)
            doc.write_text(f"# Juju diagram\n\n```{{ggarch}}\n{body}```\n", encoding="utf-8")
            keys = []
            for name in views:
                label = (rel.as_posix(), name)
                occurrences[label] += 1
                keys.extend(Figure(*label, occurrences[label], theme) for theme in ("light", "dark"))
            pages[target.with_suffix("")] = keys
    if not pages:
        raise ValueError(f"{docs}: no ggarch directives found")
    (source / "index.md").write_text(
        "# Juju diagrams\n\n```{toctree}\n" + "".join(f"{name}\n" for name in pages) + "```\n",
        encoding="utf-8",
    )
    return pages


def render(work, revision):
    work.mkdir()
    archive = work / "docs.tar"
    subprocess.run(["git", "archive", "--output", archive, revision, "docs"], cwd=REPO, check=True)
    subprocess.run(["tar", "-xf", archive, "-C", work], check=True)
    docs = work / "docs"
    source, output = work / "source", work / "html"
    source.mkdir()
    (source / "conf.py").write_text(
        'project = "Juju diagram check"\nextensions = ["myst_parser", "ggarch.sphinxcontrib_ggarch"]\n',
        encoding="utf-8",
    )
    pages = extract_directives(docs, source)
    venv.create(work / "venv", with_pip=True)
    python = work / "venv/bin/python"
    reqs = requirements(docs)
    print(f"{work.name}: {', '.join(reqs)}", flush=True)
    subprocess.run([python, "-m", "pip", "install", "-q", *reqs], check=True)
    env = dict(os.environ, PYTHONHASHSEED="1")
    env.pop("PYTHONPATH", None)
    subprocess.run([python, "-m", "sphinx", "-q", "-W", "-b", "html", source, output],
                   cwd=work, env=env, check=True)
    return read_images(output, pages)


def read_images(output, pages):
    images = {}
    for doc, keys in pages.items():
        page = output / f"{doc}.html"
        parser = FigureImages()
        parser.feed(page.read_text(encoding="utf-8"))
        if [theme for theme, _ in parser.images] != [key.theme for key in keys]:
            raise ValueError(f"{page}: missing or misordered diagram output for {keys[0].label}")
        for key, (_, url) in zip(keys, parser.images, strict=True):
            images[key] = (page.parent / unquote(url)).read_bytes()
    return images


def snapshot(page, svg, theme):
    background = "#fff" if theme == "light" else "#131519"
    data = base64.b64encode(svg).decode("ascii")
    page.set_content(
        f'<body style="margin:0;height:100vh;display:grid;place-items:center;background:{background}">'
        '<img style="max-width:calc(100vw - 24px);max-height:calc(100vh - 24px)" '
        f'src="data:image/svg+xml;base64,{data}"></body>'
    )
    page.locator("img").evaluate("img => img.decode()")
    return Image.open(BytesIO(page.screenshot())).convert("RGB")


def labels(svg):
    if svg is None:
        return Counter()
    return Counter(text for el in ElementTree.fromstring(svg).findall(SVG_TEXT)
                   if (text := " ".join("".join(el.itertext()).split())))


def compare(before, after, out):
    out.mkdir(parents=True)
    summary = []
    sections = []
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch()
        page = browser.new_page(viewport={"width": WIDTH, "height": HEIGHT}, device_scale_factor=1)
        for key in sorted(before.keys() | after.keys()):
            old, new = before.get(key), after.get(key)
            if old == new:
                continue
            a = snapshot(page, old, key.theme) if old is not None else None
            b = snapshot(page, new, key.theme) if new is not None else None
            diff = ImageChops.difference(a, b) if a is not None and b is not None else None
            if diff is not None and diff.getbbox() is None:
                continue
            status = "Added" if a is None else "Removed" if b is None else "Changed"
            summary.append(f"- **{status}:** {escape(key.label)}")
            panels = []
            for title, image in (("Before", a), ("After", b), ("Pixel difference", diff)):
                if image is None:
                    continue
                if title == "Pixel difference":
                    # Threshold each channel so even a one-level pixel change is visible.
                    image = image.point(([0] + [255] * 255) * 3)
                name = f"{len(summary)}-{len(panels)}.png"
                image.save(out / name)
                panels.append(f'<figure><figcaption>{title}</figcaption>'
                              f'<img src="{name}" alt="{title}: {escape(key.label)}"></figure>')
            text = []
            left, right = labels(old), labels(new)
            for title, delta in (("Text added", right - left), ("Text removed", left - right)):
                if delta:
                    text.append(f"<p>{title}: {escape(', '.join(sorted(delta)))}</p>")
            sections.append(f"<section><h2>{status}: {escape(key.label)}</h2>{''.join(text)}"
                            f'<div class="panels">{"".join(panels)}</div></section>')
        browser.close()

    total = f"Compared {len(before)} base and {len(after)} candidate light/dark renders."
    result = f"{len(summary)} differing renders." if summary else "No visible diagram changes."
    (out / "summary.md").write_text(
        f"## ggarch diagram comparison\n\n{total} {result}\n\n"
        + "\n".join(summary) + "\n", encoding="utf-8",
    )
    (out / "index.html").write_text(
        '<!doctype html><html lang="en"><meta charset="utf-8"><title>Juju diagram comparison</title>'
        '<style>body{font:1rem system-ui;max-width:100rem;margin:auto;padding:1rem}'
        '.panels{display:flex;flex-wrap:wrap;gap:1rem}figure{flex:1 1 21rem;margin:0}'
        'img{width:100%;height:auto;border:1px solid #888}</style>'
        f"<h1>Juju diagram comparison</h1><p>{total} {result}</p>{''.join(sections)}</html>",
        encoding="utf-8",
    )
    print(total, result)
    print("\n".join(summary))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("base", help="Juju base commit")
    parser.add_argument("candidate", help="Juju candidate commit")
    parser.add_argument("output", type=Path, help="New directory for the comparison report")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="juju-ggarch-") as temp, ThreadPoolExecutor(max_workers=2) as pool:
        base = pool.submit(render, Path(temp) / "base", args.base)
        candidate = pool.submit(render, Path(temp) / "candidate", args.candidate)
        compare(base.result(), candidate.result(), args.output)


if __name__ == "__main__":
    main()
