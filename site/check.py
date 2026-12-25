"""Check the already built public/goproof tree over loopback HTTP."""

import re
import sys
from contextlib import closing
from functools import partial
from html.parser import HTMLParser
from http.client import HTTPConnection
from http.server import HTTPServer, SimpleHTTPRequestHandler
from pathlib import Path
from threading import Thread
from urllib.parse import unquote, urljoin, urlsplit

PREFIX = "/goproof/"
PAGES = ("", "guide/", "guide/quickstart/", "guide/contracts/", "guide/cli/",
         "guide/golangci-lint/")


class Page(HTMLParser):
    def __init__(self, html):
        super().__init__()
        self.ids = set()
        self.links = []
        self.commands = []
        self.shell = False
        self.feed(html)
        self.close()

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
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
        if self.shell:
            self.commands[-1] += data

    def handle_endtag(self, tag):
        if tag == "code":
            self.shell = False


class Handler(SimpleHTTPRequestHandler):
    def list_directory(self, path):
        self.send_error(404)

    def log_message(self, *args):
        pass


def check(root, port):
    expected = {p + "index.html" for p in PAGES} | {"site.css"}
    files = {p.relative_to(root).as_posix() for p in root.rglob("*") if p.is_file()}
    if files - expected:
        raise ValueError(f"unexpected files: {sorted(files - expected)}")

    pages = {}
    failures = {}
    for path in (*PAGES, "site.css"):
        url = PREFIX + path
        with closing(HTTPConnection("127.0.0.1", port, timeout=5)) as conn:
            conn.request("GET", url)
            response = conn.getresponse()
            body = response.read().decode()
        if response.status != 200 or not body.strip():
            failures[url] = f"HTTP {response.status}, missing or empty content"
        elif path != "site.css":
            pages[url] = Page(body)

    resources = set(pages) | {PREFIX + "site.css"}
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
        required = pages if url == PREFIX else [PREFIX]
        for path in required:
            if ("a", path) not in targets:
                raise ValueError(f"{url}: missing link to {path}")
        if url.startswith(PREFIX + "guide/"):
            name = url.removeprefix(PREFIX).rstrip("/")
            source = Path("docs", "guide/README.md" if name == "guide" else name + ".md")
            if page.commands != re.findall(r"^```sh\n(.*?)^```$", source.read_text(), re.M | re.S):
                raise ValueError(f"{url}: commands differ from {source}")
    if failures:
        raise ValueError(str(failures))
    print(f"{len(pages)} pages, {links} internal references, {anchors} anchors, site.css")


if __name__ == "__main__":
    root = Path(sys.argv[1] if len(sys.argv) > 1 else "public/goproof").resolve()
    if root.name != "goproof":
        sys.exit("expected a goproof directory")
    handler = partial(Handler, directory=root.parent)
    with HTTPServer(("127.0.0.1", 0), handler) as server:
        Thread(target=server.serve_forever, args=(0.05,), daemon=True).start()
        try:
            check(root, server.server_port)
        except (OSError, ValueError) as error:
            sys.exit(str(error))
        finally:
            server.shutdown()
