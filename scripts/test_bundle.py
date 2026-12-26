"""Check a finished GoProof bundle on a host that can run it."""

import json
import os
import shutil
import subprocess
import sys
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from zipfile import ZipFile


class BundleTest(unittest.TestCase):
    binary = None
    plugin = None
    version = os.getenv("BUNDLE_VERSION", "")

    def setUp(self):
        if self.binary is None:
            self.skipTest("Pass the built executable to scripts/test_bundle.py")
        work = TemporaryDirectory()
        self.addCleanup(work.cleanup)
        root = Path(work.name).resolve()
        self.project = root / "example"
        self.project.mkdir()
        (self.project / "go.mod").write_text("module example.org/quota\n\ngo 1.26.0\n", encoding="utf-8")
        self.source = self.project / "allocate.go"
        shutil.copyfile("examples/allocate/allocate.go", self.source)
        self.temp = root / "temp dir"
        self.temp.mkdir()
        self.bin = root / "bin"
        self.bin.mkdir()
        self.cli = self.bin / ("goproof.exe" if os.name == "nt" else "goproof")
        shutil.copy(self.binary, self.cli)
        self.module_name = self.binary.stem.replace("goproof-", "goproof-go-", 1)
        goroot = subprocess.check_output(["go", "env", "GOROOT"], encoding="utf-8").strip()
        self.env = dict(
            os.environ, GOENV="off", GOWORK="off", GOFLAGS="", CGO_ENABLED="0",
            GOROOT=goroot, GOTOOLCHAIN="local", GOPROXY="off",
            GOLANGCI_LINT_CACHE=str(root / "lint-cache"),
            PATH=os.pathsep.join((str(self.bin), str(Path(goroot) / "bin"))),
        )

    def invoke(self, *args, binary=None, code=0, temp=None):
        tmp = str(temp or self.temp)
        result = subprocess.run(
            [binary or self.cli, *args], cwd=self.project, capture_output=True, encoding="utf-8", timeout=90,
            env=dict(self.env, TMPDIR=tmp, TMP=tmp, TEMP=tmp),
        )
        self.assertEqual(result.returncode, code, result.stderr + result.stdout)
        self.assertEqual(list(self.temp.glob("goproof-z3-*")), [])
        return result

    def break_example(self):
        # An invalid executable first on PATH must not affect the embedded engine.
        decoy = self.bin / ("z3.exe" if os.name == "nt" else "z3")
        decoy.write_bytes(b"invalid executable")
        decoy.chmod(0o700)
        original = self.source.read_text(encoding="utf-8")
        self.source.write_text(original.replace("return used\n", "return used + amount\n"), encoding="utf-8")
        return decoy

    def test_analysis(self):
        self.assertIsNone(shutil.which("z3", path=self.env["PATH"]))
        result = self.invoke("-json", "./...")
        doc = json.loads(result.stdout)
        self.assertEqual(doc["status"], "Proven")
        self.assertEqual(doc["counts"]["byStatus"]["Proven"], 4)
        self.assertEqual(doc["solver"]["version"].split()[0], "5.4.1")
        if self.version:
            self.assertEqual(doc["goproof"], self.version)
            self.assertIn(f"goproof {self.version} ", self.invoke("-version").stdout)
        decoy = self.break_example()
        result = self.invoke(".", code=1)
        self.assertIn("allocate.go:8:1: Violated", result.stdout)
        self.assertIn("allocate.go:14:3: Violated", result.stdout)
        self.assertEqual(decoy.read_bytes(), b"invalid executable")

    def test_go_module(self):
        # Build a separate application from the distributed archive, then
        # remove all its sources and run only the resulting executable.
        self.cli.unlink()
        with TemporaryDirectory() as work:
            root = Path(work).resolve()
            with ZipFile(self.binary.with_name(self.module_name + ".zip")) as archive:
                archive.extractall(root)
            app = root / "consumer"
            app.mkdir()
            shutil.copy(root / self.module_name / "examples/check/main.go", app)
            program = self.bin / ("check" + self.binary.suffix)
            module = "github.com/iishabakaev/goproof"
            for args in (
                ["mod", "init", "example.org/consumer"],
                ["mod", "edit", f"-replace={module}=../{self.module_name}"],
                ["get", f"{module}@v0.0.0"],
                ["build", "-o", program, "."],
            ):
                subprocess.run(["go", *args], cwd=app, env=self.env, check=True)
        result = self.invoke(".", binary=program)
        self.assertEqual(result.stdout.strip(), "Proven (4 goals)")
        self.break_example()
        result = self.invoke(".", binary=program, code=1)
        doc = json.loads(result.stderr)
        if self.version:
            self.assertEqual(doc["goproof"], self.version)
        self.assertEqual(doc["status"], "Violated")
        # Without fixed inputs the bad addition can also overflow (line 9).
        self.assertEqual(doc["counts"]["byStatus"]["Violated"], 3)
        goals = doc["packages"][0]["functions"][0]["goals"]
        self.assertEqual([g["pos"]["line"] for g in goals if g["status"] == "Violated"], [8, 9, 11])
        self.assertEqual(doc["solver"]["version"].split()[0], "5.4.1")
        result = self.invoke(".", binary=program, code=1, temp=self.temp / "missing")
        self.assertIn("prepare bundled Z3", result.stderr)

    def test_plugin(self):
        if self.plugin is None:
            self.skipTest("Pass custom-gcl as the second argument to test the plugin")
        self.cli.unlink()
        if self.version:
            self.assertIn(f"goproof-{self.version}", self.invoke("version", binary=self.plugin).stdout)
        shutil.copy("examples/golangci-lint/.golangci.yml", self.project)
        # A second package exercises concurrent go/analysis passes.
        other = self.project / "other"
        other.mkdir()
        shutil.copy(self.source, other)
        self.invoke("run", "./...", binary=self.plugin)
        self.break_example()
        result = self.invoke("run", "./...", binary=self.plugin, code=1)
        # golangci-lint v2.16 removes the working directory from message
        # text but leaves its trailing backslash on Windows.
        source = r"\allocate.go" if os.name == "nt" else "allocate.go"
        for line in (8, 9, 11):
            self.assertIn(f"allocate.go:{line}:1: Violated allocate.Allocate", result.stdout)
            self.assertIn(f"ensures {source}:{line}:1 return {source}:14:3 (goproof)", result.stdout)

    def test_no_temp_directory(self):
        # Information commands must work even when extraction is impossible.
        missing = self.temp / "missing"
        self.assertIn("bundled Z3 5.4.1", self.invoke("-version", temp=missing).stdout)
        self.assertIn("-z3-license", self.invoke("-h", temp=missing).stdout)
        self.assertEqual(self.invoke("-z3-license", temp=missing).stdout,
                         Path("internal/solver/Z3-LICENSE.txt").read_text(encoding="utf-8"))
        self.invoke("-z3-license", ".", code=3)
        result = self.invoke(".", code=3, temp=missing)
        self.assertIn("prepare bundled Z3", result.stderr)
        self.assertNotIn("Proven", result.stdout)


if __name__ == "__main__":
    if len(sys.argv) not in (2, 3):
        sys.exit("usage: python3 scripts/test_bundle.py <goproof> [<custom-gcl>]")
    if len(sys.argv) == 3:
        BundleTest.plugin = Path(sys.argv.pop()).resolve(strict=True)
    BundleTest.binary = Path(sys.argv.pop()).resolve(strict=True)
    unittest.main(verbosity=2)
