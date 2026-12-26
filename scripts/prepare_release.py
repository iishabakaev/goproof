"""Validate the bundles from one workflow run before publishing a release."""

import hashlib
import re
import shutil
import sys
from pathlib import Path
from zipfile import ZipFile

from build_bundle import WHEELS


def verify_bundles(tag):
    names = ["custom-gcl-source.zip"]
    for host in WHEELS:
        suffix = ".exe" if host.startswith("windows-") else ""
        names.extend([f"goproof-{host}{suffix}", f"custom-gcl-{host}{suffix}", f"goproof-go-{host}.zip"])
    for name in sorted(names):
        path = Path("dist") / name
        with path.open("rb") as f:
            digest = hashlib.file_digest(f, "sha256").hexdigest()
        if not path.stat().st_size or Path(f"{path}.sha256").read_text() != f"{digest}  {name}\n":
            raise ValueError(f"invalid checksum for {name}")
        if name.startswith("goproof-go-"):
            with ZipFile(path) as archive:
                stamp = archive.read(f"{path.stem}/internal/check/version.go").decode()
                if f'const bundleVersion = "{tag}"' not in stamp:
                    raise ValueError(f"{name} does not match {tag}")
        yield path, digest


def notices():
    parts = [Path("LICENSE").read_text(), Path("internal/solver/Z3-LICENSE.txt").read_text()]
    with ZipFile("dist/custom-gcl-source.zip") as source:
        for name in ("GO-LICENSE.txt", "vendor/golang.org/x/mod/LICENSE",
                     "vendor/golang.org/x/sync/LICENSE", "vendor/golang.org/x/tools/LICENSE", "LICENSE"):
            path = f"custom-gcl-source/{name}"
            parts.extend([path, source.read(path).decode()])
    return "\n".join(parts)


def prepare(tag):
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag):
        raise ValueError("expected a stable release tag")
    changelog = Path("CHANGELOG.md").read_text()
    notes = changelog.split(f"\n## {tag}\n", 1)[-1].split("\n## ", 1)[0].strip()
    if f"\n## {tag}\n" not in changelog or not notes:
        raise ValueError(f"missing changelog entry for {tag}")
    base = f"https://github.com/iishabakaev/goproof/blob/{tag}"
    notes = notes.replace("](docs/", f"]({base}/docs/")
    files = list(verify_bundles(tag))
    output = Path("release")
    output.mkdir()
    sums = []
    for path, digest in files:
        shutil.copyfile(path, output / path.name)
        sums.append(f"{digest}  {path.name}\n")
    licenses = notices().encode()
    (output / "NOTICES.txt").write_bytes(licenses)
    sums.append(f"{hashlib.sha256(licenses).hexdigest()}  NOTICES.txt\n")
    (output / "SHA256SUMS").write_text("".join(sums))
    Path("release-notes.md").write_text(notes + "\n")


if __name__ == "__main__":
    prepare(sys.argv[1])
