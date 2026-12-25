title: Home

# Check Go contracts on every return path

GoProof reads `//proof:` comments and checks your Go source without running it.
If a promise fails, the CLI shows the inputs, the branch taken and the value
that broke it.

[Run your first check →](guide/quickstart.md)
[CLI reference](guide/cli.md)

## What if a rejected request still counts?

`Allocate` must stay within quota. With 8 of 10 units used, a request for
5 should leave usage at **8**. Change one return and the rejection branch
charges all 5 units instead.

```diff
 //proof:ensures result <= limit
 ...
 if amount > limit-used {
-    return used
+    return used + amount
 }
```

**Violated · exit 1** — Recorded CLI output with shortened paths.
No check runs in your browser.

```text
allocate.go:14:3: Violated allocate.Allocate
  allocate.go:8:1: result <= limit
  used=8 limit=10 amount=5
  amount > limit-used: true
  result=13
```

The return on line 14 gives **13**, exceeding the limit by 3.
To [replay this failure](guide/quickstart.md#4-replay-one-failure), the
guide temporarily pins the three `requires` inputs to `8, 10, 5`.
Otherwise Z3 may find a different example.

**Proven · exit 0** — Restore `return used` and the original preconditions.
The Go test now gets 8, and GoProof proves all four promises for every
allowed input, including an exact fit such as `Allocate(8, 10, 2) = 10`.

## What does a proof cover?

GoProof supports ordinary functions with named `int` or `bool` inputs and
one named result of either type. Use comparisons, Boolean logic, addition,
subtraction, `if`/`else` and explicit returns. Calls, loops, assignments
and shared state are outside this subset.

A proof covers the stated promises under the preconditions for the selected
build. GoProof accounts for target-width `int` overflow in Go and uses exact
arithmetic in contracts. It cannot tell whether callers meet the preconditions
or whether the promises capture your intent.

[Learn to write contracts →](guide/contracts.md)
