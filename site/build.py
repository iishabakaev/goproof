"""MkDocs hooks for the public subset of docs/."""

from pathlib import Path
from urllib.parse import urljoin, urlsplit

from markdown.extensions import Extension
from markdown.treeprocessors import Treeprocessor
from mkdocs.exceptions import PluginError

REQUIRED = ("guide/quickstart.md", "guide/contracts.md", "guide/examples.md",
            "guide/audioplan.md", "guide/cli.md")
PAGES = ("index.md", "guide/README.md", *REQUIRED, "guide/library.md", "guide/golangci-lint.md")
ASSETS = {"site.css", "mark.svg", "preview.png"}


class RepositoryLinks(Extension, Treeprocessor):
    """Resolve Markdown links before MkDocs checks internal destinations."""

    def extendMarkdown(self, md):
        md.treeprocessors.register(self, "repository_links", 2)

    def run(self, root):
        for link in root.iter("a"):
            href = link.get("href", "")
            if href.startswith("../"):
                target = urljoin(self.source, href)
                if urlsplit(target).path not in self.pages:
                    link.set("href", target)


def on_files(files, *, config):
    for file in list(files):
        if file.src_uri not in PAGES and file.src_uri not in ASSETS:
            files.remove(file)

    config.nav = [name for name in PAGES if files.get_file_from_path(name)]
    for name in REQUIRED:
        if name not in config.nav:
            raise PluginError(f"Missing required page: {name}")

    config.markdown_extensions.append(RepositoryLinks())


def on_page_markdown(markdown, *, page, config, files):
    links = next(ext for ext in config.markdown_extensions if isinstance(ext, RepositoryLinks))
    base = config.repo_url + "/blob/main/docs/"
    links.source = base + page.file.src_uri
    links.pages = {urlsplit(base + name).path for name in config.nav}


def on_post_build(*, config):
    out = Path(config.site_dir)
    # One small, reproducible XML file is enough. MkDocs also emits a dated gzip.
    (out / "sitemap.xml.gz").unlink(missing_ok=True)

    if "index.md" not in config.nav:
        (out / "index.html").write_text(
            '<!doctype html><html lang="en"><meta charset="utf-8">'
            '<title>GoProof</title><meta http-equiv="refresh" content="0;url=guide/quickstart/">'
            '<a href="guide/quickstart/">GoProof quickstart</a></html>\n',
            encoding="utf-8",
        )

    expected = {"index.html", "sitemap.xml"} | ASSETS
    for name in config.nav:
        if name != "index.md":
            expected.add(name.removesuffix(".md").removesuffix("/README") + "/index.html")
    actual = {p.relative_to(out).as_posix() for p in out.rglob("*") if p.is_file()}
    if actual != expected:
        raise PluginError(f"Unexpected or missing output: {sorted(actual ^ expected)}")
    for name in expected:
        if str(Path(config.docs_dir).parent).encode() in (out / name).read_bytes():
            raise PluginError(f"Local build path in {name}")
