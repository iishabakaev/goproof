"""Run from the root with python3 scripts/check_guide.py.

Use a trusted checkout. Each page gets a disposable working directory.
Have Go 1.27.5, Z3 5.4.1, Python 3 with venv and pip, Git and POSIX tools
on PATH. The quickstart and plugin build need network access.
"""

import json
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
from zipfile import ZipFile

PLUGIN_DEMO = "examples/golangci-lint/README.md"
WORKSHOP = "docs/guide/examples.md"
AUDIO = "docs/guide/audioplan.md"
CLI = "docs/guide/cli.md"
LIBRARY = "docs/guide/library.md"

# Independent of the markers. Keep commands exclusively in Markdown.
PAGES = {
    "README.md": {"install": "ok", "allocate": "proven4"},
    "docs/guide/quickstart.md": {
        "install": "ok",
        "tools": "ok",
        "prepare": "ok",
        "original": "proven4",
        "mutate": "ok",
        "broken": "violation",
        "restrict": "ok",
        "pinned": "violation-pinned",
        "regression": "test-failure",
        "restore": "ok",
        "fixed": "proven4",
    },
    "docs/guide/contracts.md": {
        "install": "ok",
        "prepare-width": "ok",
        "overflow32": "overflow32",
        "same-input64": "proven4-64",
    },
    WORKSHOP: {
        "install": "ok",
        "prepare-workshop": "ok",
        "rules": "workshop",
        "break-overlap": "ok",
        "empty-slot": "empty-slot",
        "replay-slot": "slot-failure",
        "restore-rules": "workshop",
        "span386": "workshop",
        "span64": "workshop",
        "prepare-seats": "ok",
        "group-size": "group-size",
        "group-tickets": "group-tickets",
        "group-tests": "group-tests",
    },
    AUDIO: {
        "install": "ok",
        "prepare-audio": "ok",
        "audio-tests": "audio-tests",
        "audio386": "audio",
        "audio64": "audio",
        "audio-order": "audio-order",
        "replay-order": "order-test",
        "restore-audio": "audio",
    },
    CLI: {
        "install": "ok",
        "help": "help",
        "prepare-cli": "ok",
        "linux386": "proven4-32",
        "linuxamd64": "proven4-64",
        "prepare-price": "ok",
        "price": "unsupported-call",
        "timeout": "timeout4",
        "mixed": "mixed-pass",
        "no-targets": "no-targets",
        "missing-z3": "missing-z3",
        "baseline": "base-json",
        "candidate": "head-json",
        "compare386": "lost-goal",
        "compareamd64": "lost-goal",
    },
    LIBRARY: {
        "embed": "api-proven",
        "empty-selection": "api-empty",
        "quota-test": "quota-test",
        "prepare-reader": "ok",
        "read-witnesses": "read-witnesses",
    },
    PLUGIN_DEMO: {
        "build-plugin": "lint-version",
        "prepare-module": "ok",
        "lint-clean": "lint-clean",
        "break-quota": "ok",
        "lint-broken": "lint-violations",
        "restore-quota": "ok",
        "prove-quota": "proven4",
        "remove-contracts": "ok",
        "lint-plain": "lint-clean",
        "prove-plain": "no-targets",
    },
}
EXITS = {
    "audio-order": 1,
    "order-test": 1,
    "unsupported-call": 2,
    "empty-slot": 1,
    "slot-failure": 1,
    "api-empty": 1,
    "lost-goal": 1,
    "violation": 1,
    "violation-pinned": 1,
    "test-failure": 1,
    "overflow32": 1,
    "lint-violations": 1,
    "timeout4": 2,
    "no-targets": 2,
    "missing-z3": 3,
}


def blocks(page, text):
    # Keep one-line install commands easy to copy. Preserve line numbers.
    text = re.sub(r"^<!-- (# check [^\n]+) -->\n```sh$", r"```sh\n\1", text, flags=re.M)
    lines = iter(enumerate(text.splitlines(), 1))
    for number, line in lines:
        opening = re.match(r"^ {0,3}([~]{3,}|`{3,})", line)
        if not opening:
            continue
        fence = opening[1]
        closing = re.compile(r" {0,3}" + fence + fence[0] + r"*\s*")
        body = []
        for _, row in lines:
            if closing.fullmatch(row):
                break
            body.append(row)
        else:
            raise ValueError(f"{page}:{number}: unclosed fence {body[:1]}")
        if line != "```sh" or not body or not body[0].startswith("# check"):
            continue
        marker = re.fullmatch(r"# check ([\w-]+) exit=([0-9]+) expect=([\w-]+)", body[0])
        command = "\n".join(body[1:])
        if not marker or not command.strip():
            raise ValueError(f"{page}:{number}: invalid block {body[0]}")
        yield marker[1], int(marker[2]), marker[3], command


def read_plan(root):
    plan = {}
    pages = dict(PAGES)
    for path in sorted((root / "docs/guide").rglob("*.md")):
        pages.setdefault(str(path.relative_to(root)), {})
    for page, required in pages.items():
        steps = list(blocks(page, (root / page).read_text()))
        found = [(name, kind) for name, _, kind, _ in steps]
        if found != list(required.items()):
            raise ValueError(f"{page}: expected {list(required.items())}, actual {found}")
        if steps:
            plan[page] = steps
    if not plan:
        raise ValueError("no examples")
    return plan


TEST_VERSION = "v0.0.0-guide"
REQUIRES = ("used >= 0", "limit >= used", "amount >= 0")
GOALS = (
    "result <= limit",
    "result >= used",
    "amount > limit-used || result == used+amount",
    "amount <= limit-used || result == used",
)


def require(output, *parts):
    for part in parts:
        if part not in output:
            raise ValueError(f"missing {part!r}")


def check_report(name, kind, output):
    assumptions = REQUIRES
    statuses = ["Proven"] * 4
    if name in ("original", "broken", "pinned", "fixed"):
        require(
            output,
            f"GoProof={TEST_VERSION} ",
            'patterns=["./demo"]',
            "package example.org/quota/demo\n",
            "budget/function=1m0s\n",
        )
    elif name == "prove-quota":
        require(output, 'patterns=["."]', "package example.org/quota\n")
    elif name == "allocate":
        require(output, 'patterns=["./examples/allocate"]')
    if name in ("overflow32", "same-input64"):
        assumptions = ("used == 2147483647", "limit == 2147483647", "amount == 1")
    if kind == "violation-pinned":
        assumptions = ("used == 8", "limit == 10", "amount == 5")
    if kind in ("overflow32", "proven4-32", "proven4-64"):
        target = "amd64 int=64" if kind == "proven4-64" else "386 int=32"
        package = "./examples/allocate" if assumptions == REQUIRES else "./width"
        require(
            output,
            f"GOOS=linux GOARCH={target} cgo=false",
            f'tags=["demo"] patterns=["{package}"]',
            "budget/function=1m0s\n",
        )
    if kind.startswith("violation"):
        statuses = [
            "Violated",
            "Violated" if kind == "violation" else "Proven",
            "Proven",
            "Violated",
        ]
    elif kind == "overflow32":
        statuses = ["Proven", "Violated", "Proven", "Violated"]
    elif kind == "timeout4":
        statuses = ["Unknown(timeout)"] * 4

    expected = [
        f"allocate.go:{i}:1: allocate.Allocate requires {expr}"
        for i, expr in enumerate(assumptions, 5)
    ]
    for i, (status, goal) in enumerate(zip(statuses, GOALS), 8):
        line = f"allocate.go:{i}:1: {status} allocate.Allocate ensures {goal}"
        if kind == "timeout4":
            line += " (open): context deadline exceeded"
        expected.append(line)
        if status == "Violated":
            check_witness(output, line, i, goal, kind)
    actual = [
        row.split("/")[-1]
        for row in output.splitlines()
        if " allocate.Allocate requires " in row or " allocate.Allocate ensures " in row
    ]
    if actual != expected:
        raise ValueError(f"expected {expected}, actual {actual}")

    summary = "Violated" if "Violated" in statuses else "Proven"
    if kind == "timeout4":
        require(output, "summary: Unknown functions=1 open=4 incomplete=true")
    else:
        require(output, f"summary: {summary} functions=1 open=0 incomplete=false")


def check_witness(output, line, i, goal, kind):
    ret, branch = "14:3", "amount > limit-used: true"
    inputs, result = r"used=\d+ limit=\d+ amount=\d+", r"-?\d+"
    if kind == "violation-pinned":
        inputs, result = "used=8 limit=10 amount=5", "13"
    elif kind == "overflow32":
        ret, branch = "17:2", "used+amount > limit: false"
        inputs, result = "used=2147483647 limit=2147483647 amount=1", "-2147483648"
    pattern = (
        re.escape(line) + rf"\n  .*/allocate\.go:{ret}: Violated allocate\.Allocate"
        rf"\n    .*/allocate\.go:{i}:1: {re.escape(goal)}"
        rf"\n    {inputs}\n    {re.escape(branch)}\n    result={result}\n"
    )
    if not re.search(pattern, output):
        raise ValueError(f"missing witness at {ret} for {line}")


def check_snapshots(root, kind):
    directory = "baseline" if kind == "base-json" else "reports"
    goals = GOALS if kind == "base-json" else GOALS[:2] + GOALS[3:]
    for arch, bits in (("386", 32), ("amd64", 64)):
        path = root / directory / f"{arch}.json"
        doc = json.loads(path.read_text())
        try:
            build = doc["build"]
            package, = doc["packages"]
            function, = package["functions"]
            actual = (
                doc["schema"], doc["status"], doc["incomplete"], doc["counts"]["goals"],
                build["goos"], build["goarch"], build["intBits"], build["cgo"],
                package["path"], package["files"], function["name"],
                tuple(r["expr"] for r in function["requires"]),
                tuple((g["expr"], g["status"]) for g in function["goals"]),
            )
        except (KeyError, TypeError, ValueError) as exc:
            raise ValueError(f"{path}: invalid report") from exc
        expected = (
            1, "Proven", False, len(goals), "linux", arch, bits, False,
            "example.org/quota", ["allocate.go"], "Allocate", REQUIRES,
            tuple((expr, "Proven") for expr in goals),
        )
        if actual != expected:
            raise ValueError(f"{path}: expected {expected}, actual {actual}")


def workshop_snippets(*, booking=False):
    rules, seats = Path(WORKSHOP).read_text().split("## 11. Group booking\n")
    return re.findall(r"^```go\n(.*?)^```$", seats if booking else rules, re.M | re.S)


def prepare_workshop(root):
    """Paste the guide's Go blocks into the reader's scratch module."""
    snippets = workshop_snippets()
    functions = [s for s in snippets if s.startswith("//proof:")]
    test, = [s for s in snippets if not s.startswith("//proof:")]
    with (root / "rules.go").open("a") as source:
        source.write("\n".join(functions))
    (root / "rules_test.go").write_text(test)
    example = Path("examples/workshop")
    if (root / "rules.go").read_bytes() != (example / "rules.go").read_bytes():
        raise ValueError(f"{WORKSHOP}: functions differ from examples/workshop/rules.go")
    require((example / "rules_test.go").read_text(), test[test.index("func TestOverlap"):])


def go_blocks(page):
    return re.findall(r"^```go\n(.*?)^```$", Path(page).read_text(), re.M | re.S)


def check_audio(root, name, output):
    if name == "prepare-audio":
        source = "\n".join(go_blocks(AUDIO)).encode()
        if source != Path("examples/audioplan/plan.go").read_bytes() or source != (root / "plan.go").read_bytes():
            raise ValueError(f"{AUDIO}: source differs from the example")
        return
    if name == "audio-tests":
        require(output, "--- PASS: TestPlan (", "--- PASS: TestReject (", "--- PASS: TestMatches (")
        return
    if name == "replay-order":
        require(output, "--- FAIL: TestPlan ", "EAC3 plan =", "Opus plan =",
                "Second:measure Third:resample", "Second:resample Third:measure")
        return
    if name in ("audio386", "audio64"):
        target = "386 int=32" if name == "audio386" else "amd64 int=64"
        require(output, f"GOOS=linux GOARCH={target} cgo=false")
    if name == "restore-audio":
        if (root / "plan.go").read_bytes() != Path("examples/audioplan/plan.go").read_bytes():
            raise ValueError("plan.go was not restored")
        if not re.search(r"^ok\s+example\.org/audioplan\s+[0-9.]+s$", output, re.M):
            raise ValueError("missing successful audio tests")
    broken = name == "audio-order"
    status = "Violated" if broken else "Proven"
    require(output, "package example.org/audioplan\n",
            f"summary: {status} functions=3 open=0 incomplete=false",
            "plan.go:30:1: audioplan.padding requires codec == Opus || codec == EAC3",
            "plan.go:62:1: Proven audioplan.Matches safe")
    if broken:
        require(output, 'plan.go:43:1: Violated audioplan.BuildPlan ensures !ok || '
                '(plan.Second == "resample" && plan.Third == "measure")',
                "plan.go:59:2: Violated audioplan.BuildPlan\n",
                'Second: "measure", Third: "resample"', "} ok=true")
    for fn, n in (("padding", 2), ("BuildPlan", 7 if broken else 8), ("Matches", 1)):
        if output.count(f": Proven audioplan.{fn} ensures ") != n:
            raise ValueError(f"expected {n} proven postconditions for {fn}")


def check_price(output):
    doc = json.loads(output)
    package, = doc["packages"]
    method, fn = package["functions"]
    diagnostic, = fn["diagnostics"]
    goal, = fn["goals"]
    if (doc["status"] != "Unknown" or doc["incomplete"] or doc["counts"]["open"] != 1
            or (method["name"], method["status"]) != ("Less", "Skipped")
            or (fn["name"], fn["status"], goal["status"]) != ("Cheaper", "Unknown", "Unknown")
            or diagnostic["pos"] != {"file": "price.go", "line": 9, "byte": 9}
            or goal["pos"] != {"file": "price.go", "line": 7, "byte": 1}):
        raise ValueError("expected one open goal and a method call diagnostic at price.go:9:9")


def check_reader(output):
    lines = [line for line in output.splitlines() if not line.startswith("inputs ")]
    if lines != [
        "Violated",
        "Value safe probe.go:3:1",
        "body nilDereference probe.go:4:37",
        "Positive ok == (s[0] > 0) probe.go:6:1",
        "ensures indexOutOfRange probe.go:6:25",
        "return false probe.go:8:2",
        "One r == 1 probe.go:11:1",
        "return 0 probe.go:12:22",
    ] or output.count(" branches []\n") != 3:
        raise ValueError("unexpected failure phases, positions or returns from the Go reader")


def check_output(root, name, kind, output):
    if name in PAGES[AUDIO] and name != "install":
        check_audio(root, name, output)
    elif name == "prepare-price":
        price, = go_blocks(CLI)
        # MkDocs expands tabs in copied code. Exercise the documented gofmt step.
        (root / "demo/price.go").write_text(price.expandtabs(4))
    elif kind == "unsupported-call":
        check_price(output)
    elif name == "prepare-reader":
        _, _, probe, reader = go_blocks(LIBRARY)
        (root / "consumer/probe/probe.go").write_text(probe.expandtabs(4))
        (root / "consumer/reader/main.go").write_text(reader)
    elif kind == "read-witnesses":
        check_reader(output)
    elif kind == "quota-test":
        require(output, "--- PASS: TestQuota (")
    elif name == "prepare-workshop":
        prepare_workshop(root)
    elif name == "prepare-seats":
        size, *_ = workshop_snippets(booking=True)
        (root / "seats/seats.go").write_text(size)
    elif kind in ("group-size", "group-tickets"):
        size_only = kind == "group-size"
        count = 1 if size_only else 2
        require(output, "package example.org/workshop/seats\n",
                f"summary: Proven functions={count} open=0 incomplete=false")
        if (output.count(": Proven seats.Size ensures ") != 3 or
                output.count(": Proven seats.Ticket ensures ") != (0 if size_only else 5)):
            raise ValueError("unexpected group booking goals")
        if size_only:
            _, ticket, test, *_ = workshop_snippets(booking=True)
            source = root / "seats/seats.go"
            with source.open("a") as out:
                out.write("\n" + ticket)
            example = Path("examples/workshop/seats")
            if source.read_bytes() != (example / "seats.go").read_bytes():
                raise ValueError(f"{WORKSHOP}: booking code differs from {example}/seats.go")
            require((example / "seats_test.go").read_text(), test)
            (root / "seats/seats_test.go").write_text(test)
    elif kind == "group-tests":
        require(output, "--- PASS: TestTicket (", "--- PASS: TestEmpty (")
    elif kind == "workshop":
        require(output, "package example.org/workshop\n",
                "summary: Proven functions=10 open=0 incomplete=false")
        if output.count(": Proven workshop.") != 37:
            raise ValueError("expected 37 proven workshop goals")
        if name == "restore-rules":
            if not re.search(r"^ok\s+example\.org/workshop\s+[0-9.]+s$", output, re.M):
                raise ValueError("missing successful overlap test")
            if (root / "rules.go").read_bytes() != Path("examples/workshop/rules.go").read_bytes():
                raise ValueError("workshop source was not restored")
        elif name == "span386":
            require(output, "GOOS=linux GOARCH=386 int=32 cgo=false")
        elif name == "span64":
            require(output, "GOOS=linux GOARCH=amd64 int=64 cgo=false")
    elif kind == "empty-slot":
        require(output, "Violated workshop.Overlap ensures ok == (a < b && c < d && a < d && c < b)",
                "a=1 b=5 c=3 d=3\n    a == b: false\n    ok=true\n",
                "summary: Violated functions=10 open=0 incomplete=false")
    elif kind == "slot-failure":
        require(output, "--- FAIL: TestOverlap ", "Overlap(1, 5, 3, 3) = true, want false")
    elif name == "restore":
        if (root / "demo/allocate.go").read_bytes() != (
            Path.cwd() / "examples/allocate/allocate.go"
        ).read_bytes():
            raise ValueError("demo/allocate.go was not restored")
        if not re.search(r"^ok\s+example\.org/quota/demo\s+[0-9.]+s$", output, re.M):
            raise ValueError("missing successful demo test")
    elif kind == "ok":
        return
    elif kind == "api-proven":
        if "Proven (4 goals)" not in output.splitlines():
            raise ValueError("expected four proven goals from the Go API")
    elif kind == "api-empty":
        if output != "NoTargets (0 goals)\n":
            raise ValueError("expected NoTargets from the Go API")
        doc = json.loads((root / "consumer" / "report.json").read_text())
        counts = doc.get("counts", {})
        if (doc.get("status"), counts.get("goals"), counts.get("skipped")) != ("NoTargets", 0, 1):
            raise ValueError("expected one skipped function and no proof goals")
        quota, *_ = go_blocks(LIBRARY)
        (root / "consumer/main_test.go").write_text(quota)
    elif kind in ("base-json", "head-json"):
        check_snapshots(root, kind)
    elif kind == "lost-goal":
        expected = f"example.org/quota.Allocate ensures - allocate.go:10:1 {GOALS[2]} (1 -> 0)\n"
        if output != expected:
            raise ValueError(f"expected {expected!r}")
    elif kind == "help":
        require(
            output,
            "Usage: goproof [flags] [package-pattern ...]",
            "goproof -compare BASE.json HEAD.json",
            "-json",
            "-timeout duration",
            "-tags string",
        )
    elif kind == "mixed-pass":
        require(output, "--- PASS: TestFailureSolverOutcomes/violation_then_timeout (")
    elif kind == "no-targets":
        require(output, ": Skipped open=0", "summary: NoTargets ", "open=0 incomplete=false")
        if name == "prove-plain":
            require(output, "package example.org/quota\n", "function allocate.Allocate: Skipped")
        else:
            require(output, 'patterns=["./plain"]', "function allocate.Allocate: Skipped")
    elif kind == "missing-z3":
        require(
            output,
            'preconditions: z3: exec: "z3": executable file not found',
            "summary: Error functions=1 open=0 incomplete=true",
        )
    elif kind == "test-failure":
        require(output, "--- FAIL: TestAllocate ", "Allocate(8, 10, 5) = 13, want 8")
    elif kind == "lint-version":
        if not re.search(r"version v2\.16\.0-custom-gcl-\S+", output):
            raise ValueError("missing custom linter version")
    elif kind == "lint-clean":
        if output.strip() != "0 issues.":
            raise ValueError("expected 0 issues")
    elif kind == "lint-violations":
        output = output.replace(f"{root}/quota/", "")
        require(output, "2 issues:\n* goproof: 2\n")
        for i in (8, 11):
            pos = f"allocate.go:{i}:1"
            require(
                output,
                f"{pos}: Violated allocate.Allocate {GOALS[i - 8]} "
                "used=8 limit=10 amount=5 (amount > limit-used)=true result=13 "
                f"ensures {pos} return allocate.go:14:3 (goproof)",
            )
    else:
        check_report(name, kind, output)


def copy_module(src, dest):
    for file in ("go.mod", "go.sum"):
        shutil.copyfile(src / file, dest / file)
    for source in src.glob("*.go"):
        shutil.copyfile(source, dest / source.name)
    for directory in ("cmd", "internal", "examples", "plugin", "report"):
        shutil.copytree(
            src / directory, dest / directory, ignore=shutil.ignore_patterns("custom-gcl")
        )


def module_env(tmp, source):
    """Serve this revision as @latest using a private, temporary Go module cache."""
    subprocess.run(["go", "mod", "download"], cwd=source, check=True)
    module = "github.com/iishabakaev/goproof"
    proxy = tmp / "proxy"
    versions = proxy / module / "@v"
    versions.mkdir(parents=True)
    (versions / "list").write_text(TEST_VERSION + "\n")
    info = {"Version": TEST_VERSION, "Time": "2026-01-01T00:00:00Z"}
    (versions / f"{TEST_VERSION}.info").write_text(json.dumps(info))
    shutil.copyfile(source / "go.mod", versions / f"{TEST_VERSION}.mod")
    with ZipFile(versions / f"{TEST_VERSION}.zip", "w") as archive:
        for path in source.rglob("*"):
            if path.is_file():
                archive.write(path, f"{module}@{TEST_VERSION}/{path.relative_to(source)}")

    # Read the downloaded dependencies as a file proxy. Keep the test version isolated.
    cache = Path(subprocess.check_output(["go", "env", "GOMODCACHE"], text=True).strip())
    return dict(
        os.environ,
        GOWORK="off",
        GOMODCACHE=str(tmp / "modcache"),
        GOPROXY=f"{proxy.as_uri()},{(cache / 'cache/download').as_uri()}",
        GONOPROXY="none",
        GONOSUMDB=module,
    )


def main():
    count = 0
    try:
        plan = read_plan(Path.cwd())
        with TemporaryDirectory() as tmp:
            base = Path(tmp).resolve()
            source = base / "source"
            source.mkdir()
            copy_module(Path.cwd(), source)
            modules = module_env(base, source)
            for index, (page, steps) in enumerate(plan.items()):
                root = source
                env = None
                if page != PLUGIN_DEMO:
                    root = base / f"work-{index}"
                    root.mkdir()
                    bin_dir = str(base / f"bin-{index}")
                    path = os.pathsep.join((bin_dir, str(root / ".venv/bin"), os.environ["PATH"]))
                    env = dict(modules, GOBIN=bin_dir, PATH=path)
                for name, code, kind, command in steps:
                    run = subprocess.run(
                        ["sh", "-ec", command],
                        cwd=root,
                        env=env,
                        stdout=subprocess.PIPE,
                        stderr=subprocess.STDOUT,
                        text=True,
                    )
                    count += 1
                    try:
                        check_output(root, name, kind, run.stdout)
                        actual = kind
                    except (ValueError, OSError) as exc:
                        actual = str(exc)
                    print(
                        f"{page} {name} expected={code}/{kind} actual={run.returncode}/{actual}",
                        flush=True,
                    )
                    if code != run.returncode or code != EXITS.get(kind, 0) or actual != kind:
                        print(run.stdout, file=sys.stderr)
                        return 1
        return 0
    except (ValueError, OSError, subprocess.CalledProcessError) as exc:
        print(exc, file=sys.stderr)
        return 1
    finally:
        print(f"examples run: {count}")


if __name__ == "__main__":
    sys.exit(main())
