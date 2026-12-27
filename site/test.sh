#!/bin/sh
set -eu

mkdocs="$PWD/site/.venv/bin/mkdocs"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/site"
cp -R site/build.py site/mkdocs.yml site/theme "$tmp/site/"
cp -R docs "$tmp/"
cd "$tmp"

build() {
    "$mkdocs" build -f site/mkdocs.yml
}
reject() {
    if build >log 2>&1; then
        echo "Expected failure: $1" >&2
        exit 1
    fi
    grep -F "$1" log || { cat log >&2; exit 1; }
}

out=public/goproof
cli=$out/guide/cli/index.html
home=$out/index.html
build
grep -Fq 'href="guide/quickstart/">Run your first check' "$home"
grep -Fq 'href="guide/cli/">CLI reference' "$home"
grep -Fq 'href="guide/examples/">Examples' "$home"
grep -Fq 'href="guide/audioplan/">AudioPlan' "$home"
grep -Fq 'href="audioplan/">Verify an AudioPlan' "$out/guide/index.html"
grep -Fq 'href="https://github.com/iishabakaev/goproof/blob/main/examples/audioplan/plan.go"' "$out/guide/audioplan/index.html"
grep -Fq 'href="examples/#10-batch-sizing"' "$out/guide/index.html"
grep -Fq 'href="examples/#11-group-booking"' "$out/guide/index.html"
grep -Fq 'href="../examples/">Eleven Go contract examples →' "$out/guide/contracts/index.html"
grep -Fq 'id="11-group-booking"' "$out/guide/examples/index.html"
grep -Fq 'href="https://github.com/iishabakaev/goproof/blob/main/examples/workshop/seats/seats.go"' "$out/guide/examples/index.html"
grep -Fq 'href="guide/quickstart/#single-file-cli-with-z3">CLI with Z3 included' "$home"
for page in "$home" "$out/guide/index.html" "$out"/guide/*/index.html; do
    grep -Fq 'go install github.com/iishabakaev/goproof/cmd/goproof@latest' "$page"
done
grep -Fq 'href="https://github.com/iishabakaev/goproof">GitHub' "$home"
grep -Fq 'href="guide/quickstart/#4-replay-one-failure"' "$home"
grep -Fq 'allocate.go:14:3: Violated allocate.Allocate' "$home"
grep -Fq 'allocate.go:8:1: result &lt;= limit' "$home"
grep -Fq 'used=8 limit=10 amount=5' "$home"
grep -Fq 'result=13' "$home"
grep -Fq 'Proven · exit 0' "$home"
grep -Fq 'content="https://iishabakaev.github.io/goproof/preview.png"' "$home"
grep -Fq '<loc>https://iishabakaev.github.io/goproof/</loc>' "$out/sitemap.xml"
for page in quickstart contracts examples audioplan cli library; do
    grep -Fq 'class="brand" href="../.."' "$out/guide/$page/index.html"
    grep -Fq "rel=\"canonical\" href=\"https://iishabakaev.github.io/goproof/guide/$page/\"" "$out/guide/$page/index.html"
done

rm -f docs/index.md docs/guide/README.md docs/guide/library.md docs/guide/golangci-lint.md
mkdir -p docs/private
echo PRIVATE-DRAFT > docs/private/control.md
echo PRIVATE-DRAFT > docs/guide/draft.md
echo PRIVATE-DRAFT > docs/guide/private.txt
build
test "$(find "$out" -type f | wc -l)" -eq 10
test "$(grep -c '<loc>' "$out/sitemap.xml")" -eq 5
if grep -F '<loc>https://iishabakaev.github.io/goproof/</loc>' "$out/sitemap.xml"; then exit 1; fi
if grep -rF -e PRIVATE-DRAFT -e "$PWD" "$out"; then exit 1; fi
grep -Fq 'href="guide/quickstart/"' "$out/index.html"
grep -Fq 'href="../../site.css"' "$cli"
grep -Fq 'href="../contracts/#overflow-on-two-targets"' "$cli"
grep -Fq 'id="overflow-on-two-targets"' "$out/guide/contracts/index.html"
grep -Fq '<pre><code class="language-go">' "$out/guide/contracts/index.html"
grep -Fq 'href="https://github.com/iishabakaev/goproof/blob/main/CONTRIBUTING.md#test-a-working-copy"' "$cli"
cp -R "$out" baseline
build
diff -r baseline "$out"

sed '1s/.*/# New title/' docs/guide/cli.md > new
mv new docs/guide/cli.md
printf '# Contents\n\n[Plugin](golangci-lint.md)\n' > docs/guide/README.md
echo '# Plugin' > docs/guide/golangci-lint.md
build
grep -Fq '>New title</h1>' "$cli"
grep -Fq 'href="../">Guide</a>' "$cli"
grep -Fq '>Contents</h1>' "$out/guide/index.html"
grep -Fq 'href="../golangci-lint/">Plugin</a>' "$cli"
test -f "$out/guide/index.html"
test -f "$out/guide/golangci-lint/index.html"

printf '# Home\n\n[Start](guide/quickstart.md)\n' > docs/index.md
printf '\n[Home](../index.md#home)\n' >> docs/guide/cli.md
build
grep -Fq 'class="brand" href="../.."' "$cli"
grep -Fq 'href="../../#home"' "$cli"
grep -Fq 'href="guide/cli/">CLI</a>' "$out/index.html"
grep -Fq 'href="../audioplan/">Verify an AudioPlan →</a>' "$out/guide/examples/index.html"
grep -Fq 'href="../cli/">New title →</a>' "$out/guide/audioplan/index.html"

mv site/theme/site.css saved.css
reject 'Unexpected or missing output:'
mv saved.css site/theme/site.css
pwd -P >> docs/index.md
reject 'Local build path in index.html'
printf '# Home\n\n[Broken](guide/cli.md#absent-anchor)\n' > docs/index.md
reject 'absent-anchor'
rm docs/index.md
mv docs/guide/examples.md saved.md
reject 'Missing required page: guide/examples.md'
mv saved.md docs/guide/examples.md
mv docs/guide/audioplan.md saved.md
reject 'Missing required page: guide/audioplan.md'
mv saved.md docs/guide/audioplan.md
rm docs/guide/quickstart.md
reject 'Missing required page: guide/quickstart.md'
echo 'Site checks passed'
