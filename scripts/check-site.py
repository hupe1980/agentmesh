"""Check rendered metadata, release instructions and source links with Python 3.11+."""

import json
import re
import tomllib
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
SITE = ROOT / "site"
PUBLIC = SITE / "public"
config = tomllib.loads((SITE / "zola.toml").read_text())
version = config["extra"]["version"]
minimum_go = config["extra"]["minimum_go"]
base = config["base_url"].rstrip("/") + "/"
repo = config["extra"]["repo"] + "/"


def check(ok, where, reason):
    if not ok:
        raise SystemExit(f"{where}: {reason}")


class Page(HTMLParser):
    def __init__(self):
        super().__init__()
        self.fields = {}
        self.links = []
        self.reading = None
        self.headings = 0
        self.text = []

    def handle_starttag(self, tag, attrs):
        values = dict(attrs)
        if tag == "h1":
            self.headings += 1
        if tag == "title" or (tag == "script" and values.get("type") == "application/ld+json"):
            self.reading = tag
        if tag == "meta":
            key = values.get("property", values.get("name"))
            self.fields[key] = values.get("content")
        if tag == "link" and values.get("rel") == "canonical":
            self.fields["canonical"] = values["href"]
        for key in ("href", "src"):
            if key in values:
                self.links.append(values[key])

    def handle_endtag(self, tag):
        if tag == self.reading:
            self.reading = None

    def handle_data(self, data):
        self.text.append(data)
        if self.reading:
            self.fields[self.reading] = self.fields.get(self.reading, "") + data


def check_link(page, url):
    clean = unquote(urlsplit(url).path)
    if url.startswith(base):
        target = PUBLIC / clean.removeprefix(urlsplit(base).path)
        check(target.exists(), page, f"missing local asset {url}")
    if url.startswith((repo + "tree/", repo + "blob/")):
        kind, ref, rel = url[len(repo):].split("/", 2)
        path = ROOT / unquote(urlsplit(rel).path)
        check(ref in ("main", version), page, f"stale source ref {url}")
        check(path.is_file() if kind == "blob" else path.is_dir(), page, f"bad source link {url}")


check(f"go {minimum_go}\n" in (ROOT / "go.mod").read_text(), "go.mod", "Go version mismatch")
check(f"## {version} —" in (ROOT / "CHANGELOG.md").read_text(), "CHANGELOG.md", "release missing")
command = f"go run github.com/hupe1980/agentmesh/examples/quickstart@{version}"
check(command in (ROOT / "README.md").read_text(), "README.md", "install version mismatch")
seen = {"title": set(), "description": set()}
for file in sorted(PUBLIC.rglob("index.html")):
    html = file.read_text()
    check(not re.search(r"concepts/|specs/|FEEDBACK_|_prompts/|agentmesh(?:/agent)?@main", html),
          file, "private reference or branch install")
    page = Page()
    page.feed(html)
    if file.parent.relative_to(PUBLIC).as_posix() in (".", "docs", "docs/getting-started"):
        check(command in "".join(page.text), file, "quickstart version mismatch")
    data = page.fields
    expected = base + file.relative_to(PUBLIC).as_posix().removesuffix("index.html")
    check(page.headings == 1, file, "expected one h1")
    check(data.get("canonical") == data.get("og:url") == expected, file, "incorrect canonical")
    for field, values in seen.items():
        value = data.get(field)
        check(value and value not in values and value == data.get("og:" + field), file, field)
        values.add(value)
    ld = json.loads(data.get("script", "{}"))
    check(ld.get("url") == expected and ld.get("description") == data["description"], file, "JSON-LD mismatch")
    for link in page.links:
        check_link(file, link)
check(len(seen["title"]) >= 3, PUBLIC, "site build missing")
print(f"Verified {len(seen['title'])} pages for {version}")
