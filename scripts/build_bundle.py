"""Build GoProof with native Z3 for the CLI, Go API and optional custom linter. See CONTRIBUTING.md."""

import argparse
import gzip
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path
from tempfile import TemporaryDirectory
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

LINTER = "github.com/golangci/golangci-lint/v2"
LINTER_VERSION = "v2.16.0"
LINTER_SUM = "h1:Er6YTUyprObczJMwYGBKo1VGQQL8SkVxeDUWCXrGnl8="
MODULE = "github.com/iishabakaev/goproof"

# Z3Prover/z3 release z3-5.4.1. The wheels on PyPI have the same SHA-256
# digests as the release assets. Only the standalone executable is included.
VERSION = "5.4.1.0"
WHEELS = {
    "darwin-arm64": (
        "macosx_13_0_arm64",
        "9518a4cb03f49a38d4b1895b80910a12e0b0d144300472b95562426657396e01",
    ),
    "darwin-amd64": (
        "macosx_13_0_x86_64",
        "c9f20b69171ea0cf0d693b91bf6a13ec595a3aed107dd9d8c55e8e08b7125ebc",
    ),
    "linux-amd64": (
        "manylinux_2_27_x86_64",
        "e680ce083683abca5d07c3e55c2f620ff9a29cb91c548eeeea27ae29e8060522",
    ),
    "linux-arm64": (
        "manylinux_2_38_aarch64",
        "f056cb9714bb7c56ad7d25d86786b5a42c8a3c80e68b11f39af5f469b5366395",
    ),
    "windows-amd64": (
        "win_amd64",
        "4e32027ebc2077d1bb518113e370a1798746c1e7e2719144712ddd39c4e87ea6",
    ),
    "windows-arm64": (
        "win_arm64",
        "e7598a770d67f416c8d69de4c2e2f2898e849a2252c99fc8117598eb7370efff",
    ),
}


def pack_z3(tmp, target):
    platform, checksum = WHEELS[target]
    requirements = tmp / "requirements.txt"
    requirements.write_text(f"z3-solver=={VERSION} --hash=sha256:{checksum}\n")
    subprocess.run([
        sys.executable, "-m", "pip", "download", "--disable-pip-version-check",
        "--only-binary=:all:", "--no-deps", "--require-hashes", "--platform", platform,
        "-r", requirements, "--dest", tmp,
    ], check=True)
    wheel = tmp / f"z3_solver-{VERSION}-py3-none-{platform}.whl"
    name = "z3.exe" if target.startswith("windows-") else "z3"
    payload = tmp / "z3.gz"
    with ZipFile(wheel) as archive, archive.open(f"z3_solver-{VERSION}.data/data/bin/{name}") as exe:
        with payload.open("wb") as raw, gzip.GzipFile("", "wb", 6, fileobj=raw, mtime=0) as out:
            shutil.copyfileobj(exe, out)
    return payload


def write_module(module, target, payload, version):
    """Package one ordinary Go module, including the examples used to build and test it."""
    files = [
        "go.mod", "go.sum", "LICENSE", "internal/solver/Z3-LICENSE.txt",
        "examples/golangci-lint/.golangci.yml", "examples/golangci-lint/local/.custom-gcl.yml",
    ]
    for pattern in ("*.go", "cmd/goproof/*.go", "internal/*/*.go", "report/*.go",
                    "plugin/*.go", "examples/check/*.go", "examples/allocate/*.go"):
        for path in Path().glob(pattern):
            if not path.name.endswith("_test.go") and path != Path("internal/solver/external.go"):
                files.append(path)
    for path in files:
        dest = module / path
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(path, dest)

    # A different host must fail to compile instead of running the wrong
    # executable or quietly switching to PATH. Consumers need no build tags.
    (module / "internal/check/version.go").write_text(
        f'package check\n\nconst bundleVersion = "{version}"\n'
    )
    solver = module / "internal/solver"
    payload.rename(solver / "z3.gz")
    filename = "payload_" + target.replace("-", "_") + ".go"
    (solver / filename).write_text(
        'package solver\n\nimport _ "embed"\n\n'
        f'const BundledVersion = "{VERSION.removesuffix(".0")}"\n\n'
        '//go:embed z3.gz\nvar compressedZ3 string\n'
    )


def checksum(output):
    with output.open("rb") as f:
        digest = hashlib.file_digest(f, "sha256").hexdigest()
    output.with_name(output.name + ".sha256").write_text(f"{digest}  {output.name}\n")
    print(f"{output}  sha256={digest}", flush=True)


def archive_tree(tree, output):
    with ZipFile(output, "w") as out:
        for file in sorted(tree.rglob("*")):
            if file.is_file():
                info = ZipInfo(file.relative_to(tree.parent).as_posix())
                out.writestr(info, file.read_bytes(), compress_type=ZIP_DEFLATED)
    checksum(output)


def build_linter(module, output, env, version, sources):
    # Keep the actual modified linter sources for distribution. The upstream
    # custom command removes its temporary checkout after building.
    tmp = module.parent
    meta = json.loads(subprocess.check_output(
        ["go", "mod", "download", "-json", f"{LINTER}@{LINTER_VERSION}"], env=env,
    ))
    if meta["Sum"] != LINTER_SUM:
        raise ValueError(f"unexpected {LINTER} module checksum")
    with ZipFile(meta["Zip"]) as archive:
        archive.extractall(tmp)
    tree = tmp / "custom-gcl-source"
    (tmp / f"{LINTER}@{LINTER_VERSION}").rename(tree)
    (tree / "cmd/golangci-lint/plugins.go").write_text(
        f'package main\n\nimport _ "{MODULE}/plugin"\n'
    )
    # A stable relative replacement keeps private build paths out of the binary.
    module.rename(tmp / "goproof")

    def go(*args):
        subprocess.run(["go", *args], cwd=tree, env=env, check=True)

    go("mod", "edit", f"-replace={MODULE}=../goproof")
    go("mod", "tidy")
    label = f"{LINTER_VERSION}-custom-gcl-goproof-{version or 'devel'}"
    date = datetime.now(timezone.utc).date().isoformat()
    flags = f"-s -w -X main.version={label} -X main.commit={version or 'local'} -X main.date={date}"
    go("build", "-mod=readonly", f"-ldflags={flags}",
       "-o", output, "./cmd/golangci-lint")
    checksum(output)
    if sources:
        # Dependencies are identical across hosts. Supply the platform-specific
        # GoProof sources separately in the matching goproof-go-*.zip.
        go("mod", "vendor")
        shutil.rmtree(tree / "vendor" / MODULE)
        goroot = subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
        shutil.copyfile(Path(goroot) / "LICENSE", tree / "GO-LICENSE.txt")
        instructions = Path("scripts/custom-gcl-source.md").read_text()
        (tree / "BUILD.md").write_text(instructions + f"\nModified for {label} on {date}.\n")
        archive_tree(tree, output.parent / "custom-gcl-source.zip")


def build(target, plugin, version):
    system, arch = target.split("-")
    # Apply trimpath to both the CLI and the build invoked by golangci-lint.
    env = dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED="0", GOWORK="off", GOFLAGS="-trimpath")
    directory = Path("dist").resolve()
    directory.mkdir(exist_ok=True)
    suffix = ".exe" if system == "windows" else ""
    with TemporaryDirectory() as work:
        tmp = Path(work).resolve()
        module = tmp / f"goproof-go-{target}"
        write_module(module, target, pack_z3(tmp, target), version)
        output = directory / f"goproof-{target}{suffix}"
        subprocess.run([
            "go", "build", "-ldflags=-s -w", "-o", output, "./cmd/goproof",
        ], cwd=module, env=env, check=True)
        checksum(output)

        archive_tree(module, directory / (module.name + ".zip"))
        if plugin:
            output = directory / f"custom-gcl-{target}{suffix}"
            build_linter(module, output, env, version, sources=target == "linux-amd64")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", default="", help="stamp all bundles with a release tag, e.g. v1.0.0")
    parser.add_argument("--plugin", action="store_true", help="also build golangci-lint with GoProof")
    parser.add_argument("targets", nargs="*", help="default: host. Supported: " + ", ".join(WHEELS))
    args = parser.parse_args()
    if args.version and not re.fullmatch(r"v(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", args.version):
        parser.error("expected a stable release tag, e.g. v1.0.0")
    host = subprocess.check_output(["go", "env", "GOHOSTOS", "GOHOSTARCH"], text=True).split()
    targets = args.targets or ["-".join(host)]
    for target in targets:
        if target not in WHEELS:
            parser.error(f"unsupported target {target}")
    for target in targets:
        build(target, args.plugin, args.version)
