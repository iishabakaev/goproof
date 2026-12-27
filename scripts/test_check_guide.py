"""Run from the root with python3 -B scripts/test_check_guide.py -v.

The end-to-end tests use the same tools and network as check_guide.py.
"""

import json
import os
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from typing import NamedTuple

import check_guide as guide
from build_bundle import WHEELS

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
            "examples run: 68",
            "rules expected=0/workshop actual=0/workshop",
            "empty-slot expected=1/empty-slot actual=1/empty-slot",
            "replay-slot expected=1/slot-failure actual=1/slot-failure",
            "restore-rules expected=0/workshop actual=0/workshop",
            "span386 expected=0/workshop actual=0/workshop",
            "span64 expected=0/workshop actual=0/workshop",
            "group-size expected=0/group-size actual=0/group-size",
            "group-tickets expected=0/group-tickets actual=0/group-tickets",
            "group-tests expected=0/group-tests actual=0/group-tests",
            "audio-tests expected=0/audio-tests actual=0/audio-tests",
            "audio386 expected=0/audio actual=0/audio",
            "audio64 expected=0/audio actual=0/audio",
            "audio-order expected=1/audio-order actual=1/audio-order",
            "replay-order expected=1/order-test actual=1/order-test",
            "restore-audio expected=0/audio actual=0/audio",
            "price expected=2/unsupported-call actual=2/unsupported-call",
            "install expected=0/ok actual=0/ok",
            "embed expected=0/api-proven actual=0/api-proven",
            "empty-selection expected=1/api-empty actual=1/api-empty",
            "quota-test expected=0/quota-test actual=0/quota-test",
            "read-witnesses expected=0/read-witnesses actual=0/read-witnesses",
            "baseline expected=0/base-json actual=0/base-json",
            "candidate expected=0/head-json actual=0/head-json",
            "compare386 expected=1/lost-goal actual=1/lost-goal",
            "compareamd64 expected=1/lost-goal actual=1/lost-goal",
            "original expected=0/proven4 actual=0/proven4",
            "broken expected=1/violation actual=1/violation",
            "fixed expected=0/proven4 actual=0/proven4",
            "lint-broken expected=1/lint-violations actual=1/lint-violations",
        )

    def test_release_links(self):
        # prepare_release.py takes the section headed by the tag. Older
        # sections keep their original commands and download references.
        changelog = Path("CHANGELOG.md").read_text()
        version, notes = changelog.split("\n## ", 2)[1].split("\n", 1)
        self.assertRegex(version, r"^v\d+\.\d+\.\d+$")
        module = "github.com/iishabakaev/goproof"
        self.assertIn(f"go install {module}/cmd/goproof@{version}", notes)
        self.assertIn(f"go get {module}@{version}", Path("README.md").read_text())
        self.assertIn(f"go install {module}/cmd/goproof@{version}", Path(guide.WORKSHOP).read_text())
        base = f"https://{module}/releases/"
        pages = [Path("README.md"), *Path("docs/guide").glob("*.md")]
        links = [url for page in pages for url in re.findall(r"\]\(([^)]+)\)", page.read_text())
                 if url.startswith(base)]
        assets = {"SHA256SUMS", "NOTICES.txt", "custom-gcl-source.zip"}
        assets.update("goproof-" + host + (".exe" if host.startswith("windows-") else "")
                      for host in WHEELS)
        self.assertEqual(set(links), {base + "tag/" + version} |
                         {f"{base}download/{version}/{name}" for name in assets})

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
            ("audio-order", "audio-order", "summary: Violated functions=3 open=0 incomplete=false"),
            ("replay-order", "order-test", "FAIL build failed"),
            ("read-witnesses", "read-witnesses", "Violated\nreturn 0 :0:0\n"),
            ("quota-test", "quota-test", "PASS [no tests to run]"),
            ("timeout", "timeout4", "summary: NoTargets"),
            ("missing-z3", "missing-z3", "summary: Error functions=1 open=0 incomplete=true"),
        ):
            with self.subTest(name=name), self.assertRaises(ValueError):
                guide.check_output(self.root, name, kind, output)


class Edit(NamedTuple):
    before: str
    after: str
    inputs: str
    want: str
    got: str
    decisions: str
    return_offset: int  # Relative to the func line.
    failed: list[int]  # One-based ensures numbers.


class WorkshopTests(unittest.TestCase):
    # Pin only for replay. With unrestricted inputs Backup can also exceed spare.
    cases = {
        "Percent": Edit("return x", "return 0", "x=42", "42", "0", "FF", 7, [4]),
        "SeatsLeft": Edit("return 0", "return booked - seats", "seats=8 booked=10",
                          "0", "2", "T", 2, [3]),
        "CanEdit": Edit("if locked", "if locked && !owner", "owner=true editor=false locked=true",
                        "false", "true", "F", 4, [1]),
        "Order": Edit("if cancelled", "if cancelled && !sent", "paid=true sent=true cancelled=true",
                      "3", "2", "FT", 5, [1]),
        "Overlap": Edit("if a == b || c == d", "if a == b", "a=1 b=5 c=3 d=3",
                        "false", "true", "F", 4, [1]),
        "Withdraw": Edit("cost > stock-floor", "cost >= stock-floor", "stock=10 floor=4 cost=6",
                         "4", "10", "T", 2, [2]),
        "CanSpan": Edit("return a >= gap-b", "return a+b >= gap", "a=MaxInt b=1 gap=MaxInt",
                        "true", "false", "", 1, [1]),
        "Backup": Edit("return need - local", "return need", "need=5 local=3 spare=6 split=true",
                       "2", "5", "FTT", 6, [3]),
        "Advance": Edit("if step == 1 && publish", "if publish",
                        "step=0 review=true publish=true veto=false", "1", "2", "FFT", 8, [2, 5]),
        "Batch": Edit(" || (!rush && quota < low)", "",
                      "free=8 quota=2 low=3 high=6 rush=false hold=false", "8", "6", "FT", 5, [4]),
    }

    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.source = self.root / "rules.go"
        (self.root / "go.mod").write_text("module example.org/workshop\n\ngo 1.26.0\n")
        self.cli = self.root / "goproof"
        subprocess.run(["go", "build", "-o", self.cli, "./cmd/goproof"], check=True)

    def verify(self, arch, source, status):
        self.source.write_text(source)
        result = subprocess.run(
            [self.cli, "-json", "."], cwd=self.root, capture_output=True, text=True,
            env=dict(os.environ, GOWORK="off", GOOS="linux", GOARCH=arch, CGO_ENABLED="0"),
        )
        self.assertEqual(result.returncode, 0 if status == "Proven" else 1, result.stdout + result.stderr)
        doc = json.loads(result.stdout)
        self.assertEqual((doc["status"], doc["incomplete"], doc["counts"]["open"]), (status, False, 0))
        build = doc["build"]
        self.assertEqual((build["goos"], build["goarch"], build["intBits"], build["cgo"]),
                         ("linux", arch, 32 if arch == "386" else 64, False))
        package, = doc["packages"]
        return package["functions"]

    def check_replay(self, fn, lines, maximum):
        edit = self.cases[fn["name"]]
        failed = [i for i, g in enumerate(fn["goals"], 1) if g["status"] == "Violated"]
        self.assertEqual(failed, edit.failed)
        for i in edit.failed:
            goal = fn["goals"][i - 1]
            pos = goal["pos"]
            self.assertEqual((pos["file"], pos["byte"]), ("rules.go", 1))
            self.assertEqual(lines[pos["line"] - 1], "//proof:ensures " + goal["expr"])
            witness, = goal["witnesses"]
            values = [f'{v["name"]}={v["value"]}'.lower() for v in witness["inputs"]]
            self.assertEqual(" ".join(values), edit.inputs.replace("MaxInt", maximum))
            self.assertEqual(str(witness["result"]).lower(), edit.got)
            branches = witness["branches"]
            self.assertEqual([b["taken"] for b in branches], [c == "T" for c in edit.decisions])
            for branch in branches:
                pos = branch["pos"]
                self.assertEqual(lines[pos["line"] - 1][pos["byte"] - 1:], branch["expr"] + " {")
            line = fn["pos"]["line"] + edit.return_offset
            column = lines[line - 1].index("return ") + 1
            self.assertEqual(witness["returnPos"], {"file": "rules.go", "line": line, "byte": column})

    def mutations(self, source):
        page = Path(guide.WORKSHOP).read_text()
        tests = Path(shutil.copy("examples/workshop/rules_test.go", self.root)).read_text()
        original = source.split("\n\n")
        self.assertEqual(len(original), len(self.cases) + 1)
        broken, pinned = [original[0]], [original[0]]
        for (name, edit), block in zip(self.cases.items(), original[1:]):
            contract, signature, body = block.partition("func " + name + "(")
            self.assertTrue(signature, name)
            self.assertEqual(body.count(edit.before), 1, name)
            args = ", ".join(pair.split("=")[1] for pair in edit.inputs.split())
            call = f"{name}({args})"
            self.assertIn(f"`{call}`", page)
            self.assertIn(f"`{edit.before.strip()}`", page)
            if edit.after:
                self.assertIn(f"`{edit.after}`", page)
            self.assertIn(call.replace("MaxInt", "math.MaxInt"), tests)
            edited = contract + signature + body.replace(edit.before, edit.after)
            broken.append(edited)
            pin = " && ".join(pair.replace("=", " == ") for pair in edit.inputs.split())
            pinned.append("//proof:requires " + pin + "\n" + edited)
        return "\n\n".join(broken), pinned

    def run_go_tests(self, source, code):
        self.source.write_text(source)
        run = subprocess.run(["go", "test", "-count=1", "."], cwd=self.root, capture_output=True,
                             text=True, env=dict(os.environ, GOWORK="off"))
        self.assertEqual(run.returncode, code, run.stdout + run.stderr)
        return run.stdout

    def test_workshop(self):
        # Call both versions with the host toolchain, including the host's MaxInt.
        source = Path("examples/workshop/rules.go").read_text()
        bad, pinned = self.mutations(source)
        for code, text in ((1, bad), (0, source)):
            output = self.run_go_tests(text, code)
            if code:
                for name, edit in self.cases.items():
                    label = "Overlap(1, 5, 3, 3)" if name == "Overlap" else name
                    self.assertIn(f"{label} = {edit.got}, want {edit.want}", output)

        # Keep only the range promise and return zero for every input.
        weak = source.splitlines()[:3] + ["func Percent(x int) (p int) { return 0 }", ""]
        for arch, maximum in (("386", "2147483647"), ("amd64", "9223372036854775807")):
            with self.subTest(arch=arch):
                percent, = self.verify(arch, "\n".join(weak), "Proven")
                self.assertEqual([g["expr"] for g in percent["goals"]], ["0 <= p && p <= 100"])
                good = self.verify(arch, source, "Proven")
                self.assertEqual([fn["name"] for fn in good], list(self.cases))
                self.assertEqual(sum(len(fn["goals"]) for fn in good), 37)
                free = self.verify(arch, bad, "Violated")
                self.assertEqual([fn["name"] for fn in free], list(self.cases))
                for fn in free:
                    failed = [i for i, g in enumerate(fn["goals"], 1) if g["status"] == "Violated"]
                    self.assertEqual(failed, [1, 3] if fn["name"] == "Backup" else self.cases[fn["name"]].failed)
                fixed = "\n\n".join(pinned).replace("MaxInt", maximum)
                replay = self.verify(arch, fixed, "Violated")
                self.assertEqual([fn["name"] for fn in replay], list(self.cases))
                for fn in replay:
                    with self.subTest(function=fn["name"]):
                        self.check_replay(fn, fixed.splitlines(), maximum)

        span = next(block for block in pinned if "func CanSpan(" in block)
        self.verify("amd64", "package workshop\n\n" + span.replace("MaxInt", "2147483647"), "Proven")

    def verify_booking(self, arch, source, failed=()):
        size, ticket = self.verify(arch, source, "Violated" if failed else "Proven")
        self.assertEqual((size["name"], ticket["name"]), ("Size", "Ticket"))
        self.assertEqual([g["status"] for g in size["goals"]], ["Proven"] * 3)
        expected = ["Violated" if i in failed else "Proven" for i in range(1, 6)]
        self.assertEqual([g["status"] for g in ticket["goals"]], expected)
        return ticket["goals"]

    def test_group_booking(self):
        example = Path("examples/workshop/seats")
        self.source = self.root / "seats.go"
        shutil.copy(example / "seats_test.go", self.root)
        source = (example / "seats.go").read_text()
        page = Path(guide.WORKSHOP).read_text()

        def change(before, after):
            self.assertEqual(source.count(before), 1)
            self.assertIn(f"`{before}`", page)
            self.assertIn(f"`{after}`", page)
            return source.replace(before, after)

        counted = change("for i := range tickets {", "for i := 0; i < len(tickets); i++ {")
        for code in (source, counted):
            self.run_go_tests(code, 0)
            for arch in ("386", "amd64"):
                self.verify_booking(arch, code)

        # Check the general failure first. Restrict only the second run to the
        # guide's input so we can also check the path and both source positions.
        group = "len(q) == 1 && q[0].Kind == Group && q[0].Size == 3 && free == 3"
        empty = "q != nil && len(q) == 0 && free == 3"
        read = "\tn, ok := Size(q[0], free)\n"
        guard = "\tif len(q) != 1 {"
        self.assertIn(f"`{read.strip()}`", page)
        cases = [
            (change("tickets[i] = first + i", "tickets[i] = first"),
             group, 1, (4,), ["798", "0", True],
             "k=1: got (798, 0, true), want (799, 0, true)"),
            (change("return 0, free - n, true", "return 0, free, true"),
             group, 3, (2,), ["0", "3", True],
             "k=3: got (0, 3, true), want (0, 0, true)"),
            (source.replace(read, "").replace(guard, read + guard),
             empty, 0, (1, 2, 3, 4, 5), None,
             "panic: runtime error: index out of range [0] with length 0"),
        ]
        _, _, _, *pins = guide.workshop_snippets(booking=True)
        self.assertEqual(len(pins), len(cases))
        for pin, (bad, request, k, failed, result, message) in zip(pins, cases):
            output = self.run_go_tests(bad, 1)
            self.assertIn(message, output)
            self.assertIn("--- FAIL: TestEmpty " if result is None else "--- FAIL: TestTicket ", output)
            self.assertEqual(pin, f"//proof:requires {request} && k == {k}\n")
            pinned = bad.replace("func Ticket(", pin + "func Ticket(")
            for arch in ("386", "amd64"):
                with self.subTest(arch=arch, pin=pin):
                    self.verify_booking(arch, bad, failed)
                    goals = self.verify_booking(arch, pinned, failed)
                    for i in failed:
                        goal = goals[i - 1]
                        self.assertEqual(goal["pos"], {"file": "seats.go", "line": 21 + i, "byte": 1})
                        self.assertEqual(pinned.splitlines()[20 + i], "//proof:ensures " + goal["expr"])
                        witness, = goal["witnesses"]
                        self.check_ticket_witness(witness, k, result)

    def test_audio_plan(self):
        example = Path("examples/audioplan")
        self.source = self.root / "plan.go"
        source = (example / "plan.go").read_text()
        shutil.copy(example / "plan_test.go", self.root)
        self.assertEqual("\n".join(guide.go_blocks(guide.AUDIO)), source)
        self.run_go_tests(source, 0)
        read = "\ts := out[0]\n"
        guard = "\tif len(out) != 1 {"
        early = source.replace(read, "").replace(guard, read + guard)
        panic = self.run_go_tests(early, 1)
        self.assertIn("--- FAIL: TestMatches ", panic)
        self.assertIn("index out of range [0] with length 0", panic)
        for arch in ("386", "amd64"):
            with self.subTest(arch=arch):
                functions = self.verify(arch, source, "Proven")
                self.assertEqual([(fn["name"], len(fn["requires"]), len(fn["goals"])) for fn in functions],
                                 [("padding", 1, 2), ("BuildPlan", 0, 8), ("Matches", 0, 2)])
                padding, build, matches = self.verify(arch, early, "Violated")
                self.assertEqual((padding["status"], build["status"]), ("Proven", "Proven"))
                safety, equality = matches["goals"]
                self.assertEqual((safety["kind"], safety["expr"]), ("safe", ""))
                self.assertNotIn("kind", equality)
                for line, goal in enumerate((safety, equality), 62):
                    self.assertEqual(goal["status"], "Violated")
                    self.assertEqual(goal["pos"], {"file": "plan.go", "line": line, "byte": 1})
                    witness, = goal["witnesses"]
                    self.assertEqual(witness["failure"], {
                        "kind": "indexOutOfRange", "phase": "body", "index": "0", "length": "0",
                        "pos": {"file": "plan.go", "line": 65, "byte": 10},
                    })
                    self.assertEqual(witness["branches"], [])
                    self.assertNotIn("result", witness)
                    self.assertNotIn("returnPos", witness)

    def check_ticket_witness(self, witness, k, result):
        elements = [] if result is None else [{"name": "0", "value": [
            {"name": "Kind", "value": '"group"'}, {"name": "Size", "value": "3"},
        ]}]
        self.assertEqual(witness["inputs"], [
            {"name": "q", "value": {"length": str(len(elements)), "elements": elements}},
            {"name": "free", "value": "3"}, {"name": "k", "value": str(k)},
        ])
        if result is None:
            self.assertEqual(witness["failure"], {
                "kind": "indexOutOfRange", "phase": "body", "index": "0", "length": "0",
                "pos": {"file": "seats.go", "line": 29, "byte": 17},
            })
            self.assertEqual(witness["branches"], [])
            self.assertNotIn("result", witness)
            self.assertNotIn("returnPos", witness)
            return
        self.assertEqual([(b["expr"], b["taken"]) for b in witness["branches"]], [
            ("len(q) != 1", False), ("!ok", False), ("k < 0 || k >= len(tickets)", k == 3),
        ])
        line, column = (42, 3) if k == 3 else (44, 2)
        self.assertEqual(witness["returnPos"], {"file": "seats.go", "line": line, "byte": column})
        self.assertEqual(witness["result"], result)


if __name__ == "__main__":
    unittest.main()
