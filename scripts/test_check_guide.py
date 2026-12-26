"""Run from the root with python3 -B scripts/test_check_guide.py -v.

The end-to-end tests use the same tools and network as check_guide.py.
"""

import os
import shutil
import subprocess
import sys
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

import check_guide as guide

QUICK = "docs/guide/quickstart.md"
CLI = "docs/guide/cli.md"
SCRIPT = Path(guide.__file__).resolve()


def snapshot(root):
    return {p.relative_to(root): p.read_bytes() if p.is_file() else None for p in root.rglob("*")}


class GuideTests(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name) / "checkout"
        self.root.mkdir()
        self.scratch = Path(tmp.name) / "scratch"
        self.scratch.mkdir()
        shutil.copy("README.md", self.root)
        shutil.copytree("docs/guide", self.root / "docs/guide")
        self.page = self.root / QUICK
        self.original = self.page.read_text()

    def run_checker(self, code, *messages):
        before = snapshot(self.root)
        result = subprocess.run(
            [sys.executable, SCRIPT],
            cwd=self.root,
            env=dict(os.environ, TMPDIR=str(self.scratch)),
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )
        self.assertEqual(result.returncode, code, result.stdout)
        for message in messages:
            self.assertIn(message, result.stdout)
        self.assertEqual(before, snapshot(self.root))
        self.assertEqual(list(self.scratch.iterdir()), [])

    def test_complete(self):
        guide.copy_module(Path.cwd(), self.root)
        self.page.write_text(
            self.original
            + """
```sh
exit 99
```
```text
# check tools exit=0 expect=ok
exit 99
```
````markdown
```sh
# check tools exit=0 expect=ok
exit 99
```
````
"""
        )
        self.run_checker(
            0,
            "examples run: 42",
            "install expected=0/ok actual=0/ok",
            "embed expected=0/api-proven actual=0/api-proven",
            "empty-selection expected=1/api-empty actual=1/api-empty",
            "baseline expected=0/base-json actual=0/base-json",
            "candidate expected=0/head-json actual=0/head-json",
            "compare386 expected=1/lost-goal actual=1/lost-goal",
            "compareamd64 expected=1/lost-goal actual=1/lost-goal",
            "original expected=0/proven4 actual=0/proven4",
            "broken expected=1/violation actual=1/violation",
            "fixed expected=0/proven4 actual=0/proven4",
            "lint-broken expected=1/lint-violations actual=1/lint-violations",
        )

    def test_missing_comparison(self):
        page = self.root / CLI
        page.write_text(page.read_text().replace("# check compare386", "# compare386"))
        self.run_checker(1, CLI, "compare386", "examples run: 0")

    def test_module_plugin_examples(self):
        page = (self.root / "docs/guide/golangci-lint.md").read_text()
        example = Path("examples/golangci-lint")
        for config in (".custom-gcl.yml", ".golangci.yml"):
            contents = (example / config).read_text()
            self.assertIn(f"```yaml\n{contents}```", page)
        build = (example / ".custom-gcl.yml").read_text()
        self.assertIn("    version: latest\n", build)
        self.assertNotIn("path:", build)
        self.assertEqual(
            build.replace("version: latest", "path: ../../.."),
            (example / "local/.custom-gcl.yml").read_text(),
        )

    def test_wrong_change(self):
        guide.copy_module(Path.cwd(), self.root)
        page = self.root / CLI
        page.write_text(page.read_text().replace(
            "goproof -compare baseline/386.json reports/386.json",
            "echo 'example.org/quota.Allocate ensures - allocate.go:8:1 result <= limit (1 -> 0)'\nexit 1",
        ))
        self.run_checker(
            1, CLI + " compare386 expected=1/lost-goal actual=1/expected",
            "allocate.go:10:1 amount > limit-used", "allocate.go:8:1 result <= limit",
        )

    def test_unknown_flag(self):
        guide.copy_module(Path.cwd(), self.root)
        self.page.write_text(self.original.replace("-timeout=1m", "-timeot=1m", 1))
        self.run_checker(
            1,
            QUICK + " original expected=0/proven4 actual=3/",
            "flag provided but not defined: -timeot",
        )

    def test_wrong_exit(self):
        guide.copy_module(Path.cwd(), self.root)
        self.page.write_text(self.original.replace("broken exit=1", "broken exit=0"))
        self.run_checker(1, QUICK + " broken expected=0/violation actual=1/violation")

    def test_empty(self):
        for path in self.root.rglob("*.md"):
            path.write_text("")
        self.run_checker(1, "README.md", "allocate", "examples run: 0")

    def test_invalid_plan_before_execution(self):
        swapped = self.original.replace("# check prepare ", "# check tools ").replace(
            "# check tools ", "# check prepare ", 1
        )
        self.page.write_text(swapped)
        self.run_checker(1, QUICK, "examples run: 0")
        for change in (
            ("# check tools", "# tools"),
            ("# check prepare ", "# check tools "),
            ("# check tools exit", "# check tools status"),
            ("# check tools ", "# check temp "),
            ("expect=ok", "expect=unknown"),
            ("expect=proven4", "expect=ok"),
        ):
            with self.subTest(change=change):
                self.page.write_text(self.original.replace(*change, 1))
                self.run_checker(1, QUICK, "examples run: 0")
        self.page.write_text(self.original + "\n```sh\n# check extra exit=0 expect=ok\n")
        self.run_checker(1, QUICK, "unclosed fence", "examples run: 0")
        self.page.unlink()
        self.run_checker(1, QUICK, "examples run: 0")

    def test_proof_scope(self):
        report = """GOOS=linux GOARCH=386 int=32 cgo=false
tags=["demo"] patterns=["./examples/allocate"]
solver=z3 budget/function=1m0s
allocate.go:5:1: allocate.Allocate requires used >= 0
allocate.go:6:1: allocate.Allocate requires limit >= used
allocate.go:7:1: allocate.Allocate requires amount >= 0
allocate.go:8:1: Proven allocate.Allocate ensures result <= limit
allocate.go:9:1: Proven allocate.Allocate ensures result >= used
allocate.go:10:1: Proven allocate.Allocate ensures amount > limit-used || result == used+amount
allocate.go:11:1: Proven allocate.Allocate ensures amount <= limit-used || result == used
summary: Proven functions=1 open=0 incomplete=false
"""
        guide.check_report("linux386", "proven4-32", report)
        for token in (
            "int=32",
            "demo",
            "1m0s",
            "used >= 0",
            "result <= limit",
            "9:1",
            "10:1",
            "11:1",
            "open=0",
        ):
            with self.subTest(token=token), self.assertRaises(ValueError):
                guide.check_report("linux386", "proven4-32", report.replace(token, "changed"))

    def test_free_and_pinned_witness(self):
        line = "allocate.go:8:1: Violated allocate.Allocate ensures result <= limit"
        evidence = (
            line
            + """
  /demo/allocate.go:14:3: Violated allocate.Allocate
    /demo/allocate.go:8:1: result <= limit
    used=1 limit=2 amount=3
    amount > limit-used: true
    result=4
"""
        )
        guide.check_witness(evidence, line, 8, "result <= limit", "violation")
        with self.assertRaises(ValueError):
            guide.check_witness(evidence, line, 8, "result <= limit", "violation-pinned")
        for token in ("14:3", "go:8:1: result", "used=1", "true", "result=4"):
            with self.subTest(token=token), self.assertRaises(ValueError):
                guide.check_witness(
                    evidence.replace(token, ""), line, 8, "result <= limit", "violation"
                )

    def test_unrelated_failures(self):
        for name, kind, output in (
            ("embed", "api-proven", "NoTargets (0 goals)\n"),
            ("empty-selection", "api-empty", "Error (0 goals)\n"),
            ("lint-broken", "lint-violations", 'plugin "goproof" not found'),
            (
                "lint-broken",
                "lint-violations",
                "allocate.go:12:1: Error (goproof)\n2 issues:\n* goproof: 2\n",
            ),
            ("regression", "test-failure", "FAIL build failed"),
            ("mixed", "mixed-pass", "PASS [no tests to run]"),
            ("timeout", "timeout4", "summary: NoTargets"),
            ("missing-z3", "missing-z3", "summary: Error functions=1 open=0 incomplete=true"),
        ):
            with self.subTest(name=name), self.assertRaises(ValueError):
                guide.check_output(self.root, name, kind, output)


if __name__ == "__main__":
    unittest.main()
