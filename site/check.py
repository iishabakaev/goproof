"""Check the already built public/goproof tree over loopback HTTP."""

import json
import re
import sys
from collections import defaultdict
from contextlib import closing
from functools import partial
from html.parser import HTMLParser
from http.client import HTTPConnection
from http.server import HTTPServer, SimpleHTTPRequestHandler
from pathlib import Path
from threading import Thread
from urllib.parse import unquote, urljoin, urlsplit
from xml.etree import ElementTree

ORIGIN = "https://iishabakaev.github.io"
PREFIX = "/goproof/"
PAGES = ("", "guide/", "guide/quickstart/", "guide/contracts/", "guide/examples/",
         "guide/audioplan/", "guide/cli/", "guide/library/", "guide/golangci-lint/")
ASSETS = ("site.css", "mark.svg", "preview.png", "sitemap.xml")


class Page(HTMLParser):
    def __init__(self, html):
        super().__init__()
        self.ids = set()
        self.links = []
        self.commands = []
        self.shell = False
        self.head = False
        self.meta = defaultdict(list)
        self.capture = None
        self.headings = 0
        self.feed(html)
        self.close()

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if tag == "h1":
            self.headings += 1
        if tag == "head":
            self.head = True
        if self.head:
            if tag == "meta":
                key = attrs.get("name") or attrs.get("property", "")
                self.meta[key.lower()].append(attrs.get("content", ""))
            if tag == "title" or (tag == "script" and attrs.get("type") == "application/ld+json"):
                self.capture = tag
                self.meta[tag].append("")
            if tag == "link" and attrs.get("rel") == "canonical":
                self.meta["canonical"].append(attrs.get("href"))
                return
        if "id" in attrs:
            self.ids.add(attrs["id"])
        for attr in ("href", "src"):
            if attr in attrs:
                kind = attrs.get("rel") if tag == "link" else tag
                self.links.append((kind, attrs[attr], self.getpos()[0]))
        if tag == "code" and attrs.get("class") == "language-sh":
            self.shell = True
            self.commands.append("")

    def handle_data(self, data):
        if self.capture:
            self.meta[self.capture][-1] += data
        if self.shell:
            self.commands[-1] += data

    def handle_endtag(self, tag):
        if tag == "head":
            self.head = False
        if tag == self.capture:
            self.capture = None
        if tag == "code":
            self.shell = False


def check_metadata(pages):
    seen = {"title": set(), "description": set()}
    for url, page in pages.items():
        meta = page.meta
        if page.headings != 1:
            raise ValueError(f"{url}: expected one h1")
        for key, values in seen.items():
            if len(meta[key]) != 1 or not meta[key][0].strip() or meta[key][0] in values:
                raise ValueError(f"{url}: missing or duplicate {key}")
            values.add(meta[key][0])
            if meta["og:" + key] != meta[key]:
                raise ValueError(f"{url}: inconsistent og:{key}")
        for key in ("robots", "googlebot", "bingbot"):
            if re.search(r"\b(noindex|nofollow|none)\b", " ".join(meta[key]), re.I):
                raise ValueError(f"{url}: restrictive {key} directive")
        for key in ("canonical", "og:url"):
            if meta[key] != [ORIGIN + url]:
                raise ValueError(f"{url}: incorrect {key}")
        if meta["og:image"] != [ORIGIN + PREFIX + "preview.png"]:
            raise ValueError(f"{url}: incorrect og:image")
        expected = "SoftwareSourceCode" if url == PREFIX else "BreadcrumbList"
        data = json.loads(meta["script"][0]) if len(meta["script"]) == 1 else None
        if not isinstance(data, dict) or data.get("@type") != expected:
            raise ValueError(f"{url}: expected {expected} JSON-LD")


def check_sitemap(body):
    ns = "{http://www.sitemaps.org/schemas/sitemap/0.9}"
    root = ElementTree.fromstring(body)
    entries = root.findall(ns + "url")
    urls = [loc.text for entry in entries for loc in entry.findall(ns + "loc")]
    expected = {ORIGIN + PREFIX + path for path in PAGES}
    if (root.tag != ns + "urlset" or any(len(entry.findall(ns + "loc")) != 1 for entry in entries)
            or len(urls) != len(expected) or set(urls) != expected):
        raise ValueError("sitemap.xml: expected each public canonical URL exactly once")


class Handler(SimpleHTTPRequestHandler):
    def list_directory(self, path):
        self.send_error(404)

    def log_message(self, *args):
        pass


def check(root, port):
    expected = {p + "index.html" for p in PAGES} | set(ASSETS)
    files = {p.relative_to(root).as_posix() for p in root.rglob("*") if p.is_file()}
    if files - expected:
        raise ValueError(f"unexpected files: {sorted(files - expected)}")

    pages = {}
    failures = {}
    for path in (*PAGES, *ASSETS):
        url = PREFIX + path
        with closing(HTTPConnection("127.0.0.1", port, timeout=5)) as conn:
            conn.request("GET", url)
            response = conn.getresponse()
            body = response.read()
        if response.status != 200 or not body.strip():
            failures[url] = f"HTTP {response.status}, missing or empty content"
        elif path == "sitemap.xml":
            check_sitemap(body)
        elif path in PAGES:
            pages[url] = Page(body.decode())

    check_metadata(pages)
    resources = set(pages) | {PREFIX + name for name in ASSETS}
    links = anchors = 0
    for url, page in pages.items():
        targets = set()
        for tag, href, line in page.links:
            target = urlsplit(urljoin(url, href))
            if tag == "a" and target.netloc and target.scheme in ("http", "https", ""):
                continue
            path = target.path
            source = f"{url}:{line}: {href}"
            if path in failures:
                raise ValueError(f"{source}: {failures[path]}")
            if target.scheme or target.netloc or path not in resources:
                raise ValueError(f"{source}: unknown local target or outside {PREFIX}")
            if target.fragment:
                if path not in pages or unquote(target.fragment) not in pages[path].ids:
                    raise ValueError(f"{source}: missing anchor")
                anchors += 1
            targets.add((tag, path))
            links += 1
        if ("stylesheet", PREFIX + "site.css") not in targets:
            raise ValueError(f"{url}: missing stylesheet")
        if ("icon", PREFIX + "mark.svg") not in targets:
            raise ValueError(f"{url}: missing icon")
        required = pages if url == PREFIX else [PREFIX]
        for path in required:
            if ("a", path) not in targets:
                raise ValueError(f"{url}: missing link to {path}")
        name = url.removeprefix(PREFIX).rstrip("/") or "index"
        source = Path("docs", "guide/README.md" if name == "guide" else name + ".md")
        if page.commands != re.findall(r"^```sh\n(.*?)^```$", source.read_text(), re.M | re.S):
            raise ValueError(f"{url}: commands differ from {source}")
    if failures:
        raise ValueError(str(failures))
    print(f"{len(pages)} pages, {links} internal references, {anchors} anchors, metadata and sitemap.xml")


if __name__ == "__main__":
    root = Path(sys.argv[1] if len(sys.argv) > 1 else "public/goproof").resolve()
    if root.name != "goproof":
        sys.exit("expected a goproof directory")
    handler = partial(Handler, directory=root.parent)
    with HTTPServer(("127.0.0.1", 0), handler) as server:
        Thread(target=server.serve_forever, args=(0.05,), daemon=True).start()
        try:
            check(root, server.server_port)
        except (OSError, ValueError, ElementTree.ParseError) as error:
            sys.exit(str(error))
        finally:
            server.shutdown()
