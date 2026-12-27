"""Run after the full MkDocs build from the repository root."""

import shutil
import subprocess
import sys
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory


class SiteTest(unittest.TestCase):
    def check(self, code, message, source=None):
        result = subprocess.run(
            [sys.executable, "site/check.py", self.root], capture_output=True, text=True
        )
        self.assertEqual(result.returncode, code, result.stderr)
        self.assertIn(message, result.stderr if code else result.stdout)
        if source is not None:
            self.assertRegex(result.stderr, rf"^/goproof/{source}:\d+: ")

    def test_artifact(self):
        cases = [
            ("guide/examples/index.html", None, None, "guide/examples/: HTTP 404"),
            ("guide/audioplan/index.html", None, None, "guide/audioplan/: HTTP 404"),
            ("guide/library/index.html", None, None, "guide/library/: HTTP 404"),
            ("guide/golangci-lint/index.html", None, None, "guide/golangci-lint/: HTTP 404"),
            ("guide/cli/index.html", "#overflow-on-two-targets", "#absent",
             "../contracts/#absent: missing anchor"),
            ("guide/index.html", "#11-group-booking", "#lost-booking",
             "examples/#lost-booking: missing anchor"),
            ("guide/examples/index.html", "goproof ./seats", "goproof .", "commands differ"),
            ("guide/audioplan/index.html", "plan.orig", "wrong.orig", "commands differ"),
            ("guide/cli/index.html", "../../site.css", "/site.css",
             "/site.css: unknown local target"),
            ("guide/cli/index.html", "../contracts/", "../absent/", "../absent/: unknown"),
            ("guide/cli/index.html", "prepare-cli", "wrong", "commands differ"),
            ("index.html", "go install", "go build", "commands differ"),
            ("guide/cli/index.html", 'rel="stylesheet"', 'rel="other"', "missing stylesheet"),
            ("index.html", 'href="guide/golangci-lint/"', 'href="guide/"',
             "missing link to /goproof/guide/golangci-lint/"),
            ("index.html", "<h1 ", "<h1>Extra</h1><h1 ", "expected one h1"),
            ("index.html", "<title>", "<title>Duplicate</title><title>", "duplicate title"),
            ("index.html", 'name="description"', 'name="other"', "missing or duplicate description"),
            ("index.html", "<head>", '<head><meta name="robots" content="NOINDEX, follow">',
             "restrictive robots directive"),
            ("guide/cli/index.html", 'rel="canonical" href="https:', 'rel="canonical" href="http:',
             "incorrect canonical"),
            ("index.html", 'rel="icon"', 'rel="other"', "missing icon"),
            ("index.html", 'property="og:title"', 'property="other"', "inconsistent og:title"),
            ("index.html", 'property="og:url"', 'property="other"', "incorrect og:url"),
            ("index.html", "preview.png", "missing.png", "incorrect og:image"),
            ("guide/cli/index.html", "BreadcrumbList", "Thing", "expected BreadcrumbList JSON-LD"),
            ("sitemap.xml", "guide/quickstart/", "guide/", "sitemap.xml: expected"),
            ("sitemap.xml", "</loc>", "</loc><loc>/draft/</loc>", "sitemap.xml: expected"),
            ("sitemap.xml", "https://iishabakaev.github.io/", "/", "sitemap.xml: expected"),
            ("sitemap.xml", None, None, "sitemap.xml: HTTP 404"),
            ("draft.txt", "", "private", "unexpected files"),
        ]
        with TemporaryDirectory() as tmp:
            self.root = shutil.copytree(Path("public/goproof"), Path(tmp) / "goproof")
            self.check(0, "9 pages")
            for name, old, new, error in cases:
                with self.subTest(error=error):
                    path = self.root / name
                    original = path.read_text() if path.exists() else None
                    if new is None:
                        path.unlink()
                    else:
                        path.write_text((original or "").replace(old, new))
                    try:
                        source = None
                        if new is None:
                            source = ""
                        elif old in ("#overflow-on-two-targets", "../../site.css", "../contracts/"):
                            source = "guide/cli/"
                        self.check(1, error, source)
                    finally:
                        if original is None:
                            path.unlink()
                        else:
                            path.write_text(original)
                    self.check(0, "9 pages")


if __name__ == "__main__":
    unittest.main()
