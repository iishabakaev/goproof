title: Home

<div class="hero" markdown="1">
<div class="wrap split" markdown="1">
<div class="intro" id="check-go-contracts-on-every-return-path" markdown="1">

<p class="eyebrow">Formal verification for Go</p>

# Verify Go contracts on *every return path*

Write a contract in `//proof:` comments. GoProof checks every allowed
input without running your code. See which inputs lead to a wrong
result or an unsafe access.

<p class="requirements">Already have Go 1.26+ and Z3 on <code>PATH</code>?</p>

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
goproof ./...
```

[Run your first check →](guide/quickstart.md)
[CLI with Z3 included](guide/quickstart.md#single-file-cli-with-z3)

</div>
<figure class="demo" markdown="1">
<div class="editor" markdown="1">
<div class="file">
  <span>allocate.go</span>
  <div class="switch" role="radiogroup" aria-label="Example version">
    <label><input type="radio" name="version" value="bug" checked>With bug</label>
    <label><input type="radio" name="version" value="fix">Fixed</label>
  </div>
</div>
<pre class="source"><code><span data-line="8">//proof:ensures result &lt;= limit</span>
<span data-line="…"></span>
<span data-line="13"><b>if</b> amount &gt; limit-used {</span>
<span data-line="14">    <b>return</b> used<span class="bug"> + amount</span></span>
<span data-line="15">}</span>
<span data-line="16"></span>
<span data-line="17"><b>return</b> used + amount</span></code></pre>
<div class="output" aria-live="polite" markdown="1">
<div class="bug" markdown="1">

**Violated · exit 1**

```text
allocate.go:14:3: Violated allocate.Allocate
  allocate.go:8:1: result <= limit
  used=8 limit=10 amount=5
  amount > limit-used: true
  result=13
```

</div>
<div class="fix" markdown="1">

**Proven · exit 0**

```text
allocate.go:8:1: Proven allocate.Allocate
  ensures result <= limit

summary: Proven functions=1 open=0
  incomplete=false
```

</div>
</div>
</div>
<figcaption>Recorded CLI output, shortened for display. No code runs in your browser.</figcaption>
</figure>
</div>
</div>

<section class="wrap split example" markdown="1">
<div markdown="1">

## What if a rejected request still counts?

With 8 of 10 units used, [`Allocate`](../examples/allocate/allocate.go)
should reject a request for 5 and leave usage at **8**. Changing the return
on line 14 to `used + amount` charges all 5 units instead.

The result is **13**, breaking the limit on line 8. To
[replay this failure](guide/quickstart.md#4-replay-one-failure) in a Go
test, the quickstart fixes the inputs at `8, 10, 5`. With the original
preconditions, Z3 may find a different example.

</div>
<div class="quota" markdown="1">

<div class="meter" aria-hidden="true">
  <div><span>Used <b>8</b></span><span>Requested <b>+5</b></span></div>
  <div class="units"></div>
  <div><span>Limit 10</span><strong>13</strong></div>
</div>

Restore `return used` and the original preconditions. The Go test now gets
8, and GoProof proves all four postconditions for every allowed input,
including an exact fit such as `Allocate(8, 10, 2) = 10`.

</div>
</section>

<div class="wrap split scope" markdown="1">
<section markdown="1">

## What does a proof cover?

A Go test checks the calls you write. For every input allowed by
`requires`, GoProof checks that the function returns safely and each
`ensures` condition holds. Use `//proof:safe` alone to check safety.
If the solver times out, an unresolved goal stays
[`Unknown`](guide/cli.md#open-goals-and-incomplete-reports).

In v1.1.0 you can check structs, strings, assignments, multiple named
results and calls to proven helpers in the same package. The
[group booking example](guide/examples.md#11-group-booking) combines a
guarded slice read with a loop that fills a fresh `[]int`.

GoProof accounts for
[target-width overflow](guide/contracts.md#overflow-on-two-targets) in Go
and uses exact arithmetic in contracts. Check callers outside the
verified code separately and review what each contract promises.

</section>
<section markdown="1">

## Use GoProof in your project

- [CLI reference](guide/cli.md)
  Choose a target, set a timeout and interpret exit codes.
- [Write a contract](guide/contracts.md)
  Check a function in your own Go package.
- [Verify an AudioPlan](guide/audioplan.md)
  Catch an out-of-order operation before running the encoder.
- [Use the Go library](guide/library.md)
  Embed Z3 in a test or build tool and require a proof.
- [Read a counterexample](guide/cli.md#find-the-cause-of-a-result)
  Find the return or unsafe access that broke a promise.
- [Add the golangci-lint plugin](guide/golangci-lint.md)
  Run a custom linter with GoProof and Z3 included.
- [Compare two JSON reports](guide/cli.md#compare-proof-scope)
  Catch deleted goals or changed preconditions in CI, even when both builds pass.

</section>
</div>
