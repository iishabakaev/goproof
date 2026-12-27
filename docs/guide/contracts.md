# Contracts

A contract describes the inputs a function accepts and what it must
return. GoProof reads ordinary Go comments, so your package needs no
GoProof import or runtime dependency.

## Check your own package

Use [the CLI with Z3 included](quickstart.md#single-file-cli-with-z3)
or, with Go 1.26+ and Z3 on `PATH`, install the smaller build.

<!-- # check install exit=0 expect=ok -->
```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
```

In a package in your own Go module, add this function to a non-test
Go file after any imports.

```go
//proof:requires used >= 0
//proof:requires limit >= used
//proof:ensures left >= 0
//proof:ensures left + used == limit
func Remaining(used, limit int) (left int) {
	return limit - used
}
```

Run `goproof .` from that package. Look for two `Proven` goals on
`Remaining`. The first says the remaining quota is nonnegative. The
second rules out a function that always returns zero.

Without `limit >= used`, the remaining quota could be negative even for
small inputs such as `Remaining(5, 3)`. Without `used >= 0`, a caller could pass
`used = -1` and the largest possible `int` as `limit`. The subtraction
would overflow, leaving a negative result.

## How verification works

For each supported function in the [selected build](cli.md#select-packages-and-a-target),
GoProof checks three things.

1. **Can the function be called?** At least one feasible input must
   satisfy all `requires` lines together. Contradictory preconditions
   are `Invalid`.
2. **Does every allowed input reach a normal return?** GoProof checks
   path coverage, the preconditions of helpers and the safety of
   operations such as indexing. A confirmed panic breaks every goal
   of that function, including `//proof:safe`.
3. **Does the result meet each promise?** Every `ensures` must be
   safe to evaluate and true on every return path. GoProof checks
   counterexamples against the typed source before reporting `Violated`.
   It does not execute the package.

If a check runs out of time or exceeds the [path limit](cli.md#path-limit),
unresolved goals stay `Unknown`.

## Placement and scope

Put each directive on its own line in the documentation comment directly
above `func`. A line containing just `//` keeps the group together. An empty
source line separates it. Use the exact case and prefix shown above, with
a space or tab before each expression. Write one Boolean expression per
`requires` or `ensures` line, without a trailing comment.

Both LF and CRLF line endings are valid. A carriage return (`\r`) anywhere
else in a directive makes the entire function's contract `Invalid`. GoProof
reports the byte position of the first such character in the directive.

| Directive | Meaning | Example |
| --- | --- | --- |
| `//proof:requires` | Restrict inputs using parameter values at entry. | `used >= 0` |
| `//proof:ensures` | Check safe return and a property of the original inputs and named results. | `left + used == limit` |
| `//proof:safe` | Check safe return alone. Write this directive at most once, without an expression. | `//proof:safe` |

All preconditions apply to every goal. Without `requires`, every input
of the supported types is in scope. Use at least one `ensures` or `safe`.
Each adds a separate goal. A repeated `safe`, an argument to `safe` or a
contract with only preconditions is `Invalid`.

Parameters in **both** kinds of expression always refer to the entry
values. For example, after `x = 0` in the body, `ensures r == x` still
compares `r` with the caller's original `x`. Only `ensures` can use results.
Use the names in the signature. You can also use visible scalar constants,
including qualified constants from imports in this file. Signature names
take precedence, even over `true` and `false`. Locals and mutable package
variables are unavailable in directives.

Detached directives and directives inside a body, after code or at the
start of a block comment are invalid. So are unknown keywords, `// proof:`,
`//go:ensures`, `//go:requires` and `//go:safe`. An unrelated prefix like
`//prof:` can pass as plain text. A function without directives is `Skipped`.

## Expressions and Go bodies

Use an ordinary function with a body. Give every parameter and result
a name other than `_`. At least one result is required. Methods, generic
and variadic functions are outside the subset.

**Values.** Use `int`, `bool`, `string` and types defined on them, such
as `type Codec string`. Use named structs in signatures, with direct
fields that can themselves hold supported values. Embedded fields,
blank fields, type aliases, recursive types and whole-struct comparisons
are unsupported. Compare individual fields, as in
[AudioPlan](audioplan.md#build-the-plan).

**Expressions.** Follow Go precedence and use parentheses to group
expressions. Use decimal integer literals without separators or leading
zeros except for `0`, Go string literals, `true` and `false`.

- Use `+`, binary and unary `-`, `<`, `<=`, `>` and `>=` on integers.
  Use `!`, `&&` and `||` on Booleans. Use `==` and `!=` on compatible
  scalars. Two typed scalar operands in a directive must have identical
  types. String equality compares bytes. String ordering, concatenation
  and `len` on a string are unsupported.
- Read direct fields (`p.Layout`), dereference pointers (`*p`), use
  `len(s)` on slices and read elements with an integer index (`s[i]`).
  Compare a pointer or slice with `nil`. You cannot compare addresses.
  The only call in a directive is the built-in `len` on a slice.

**Bodies.** Use blocks, `if` (including an initializer), `else`, local
`var` declarations, `:=` and `=`. Assign to variables and direct fields
of value structs. Struct literals, zero values and copies follow Go
semantics. Multiple assignment evaluates the operands before writing
left to right. You can read and assign named results and use a bare
`return` or return explicit values. Compound assignments, conversions,
`defer`, `panic`, mutable globals and I/O are unsupported. GoProof checks
the whole body, including unreachable code.

### Direct calls

Call a helper by name in the same selected package. The helper needs
its own fully proven contract. GoProof uses the helper's checked body
to compute its results. It must prove the helper's `requires` at each
reached call, including calls whose result is discarded.

For example, [`BuildPlan`](audioplan.md#build-the-plan) rejects unknown
codecs **before** calling `padding`. Moving the call before that guard
leaves the caller's goals `Unknown`. An unproven precondition at a call
does not supply a counterexample to the caller's postconditions. A
missing or unproven helper, recursion, method calls, dynamic calls and
cross-package calls also prevent proof. A helper that allocates a local
slice can be checked on its own but cannot be called from checked code.

### Read safety

Use pointers to supported values and slices of scalars or structs
without pointer or slice fields. Inputs are read-only snapshots. A nil
slice has length zero. A zero-length slice can also be non-nil.
Guard the operation you actually perform.

```go
//proof:requires 0 <= i && i < len(s)
//proof:safe
func At(s []int, i int) (v int) {
	return s[i]
}
```

`safe` checks that `At` can return normally on those inputs. It does
not specify which element to return. Add `//proof:ensures v == s[i]`
to check that too. A nil dereference or out-of-range index in the
body can violate both goals. A bad access in an `ensures` expression
can violate that goal even when the body returned safely.

Inside one expression, `&&` and `||` short-circuit from left to right.
For example, `len(s) > 0 && s[0] > 0` safely excludes empty slices.
Reversing the operands makes that precondition `Invalid` if no other
precondition excludes an empty slice. Separate `requires` lines are
unordered. An undefined read makes the contract invalid if no other
line is definitely false on that input.

### Local slices and loops

For writable storage, declare a fresh `dst := make([]int, n)` or
`var dst = make([]int, n)`. The length is fixed, the elements start at
zero and even an empty allocation is non-nil. Read and write individual
elements directly. Keep one owner. Copying, replacing, passing or
returning that slice, writing through a pointer or input slice,
reslicing and `append` are unsupported.

The [group booking](examples.md#11-group-booking) shows a full pass.
Use `for i := range dst` or `for i := 0; i < len(dst); i++` with one
assignment such as `dst[i] = first + i`. A stable bound `i < n` needs
a proof that `n == len(dst)`. The value may use the counter, integer
constants, stable integers and direct fields with `+` and `-`. Calls
and element reads in the loop body are unsupported.

GoProof checks this pattern by induction. Before iteration `i` the
prefix below `i` has the specified values and the rest is unchanged.
The next store extends the prefix by one. The remaining length decreases
to zero, so the loop finishes. GoProof can also diagnose a shifted
store at `i+1` or `i-1`. It does not infer general loop invariants.

A negative runtime length can cause a confirmed violation. A length
above the [allocation limit](cli.md#other-limits) leaves the check
open. The proof assumes enough memory for supported allocations.

### Invalid contract or unsupported Go?

The same operator can lead to different diagnostics depending on where
you use it. Try these edits to `Remaining` separately.

* Change the second goal to `//proof:ensures left + used == limit * 1`.
  The contract parser rejects `*`. The whole contract is `Invalid` (exit 3).
* Keep the original goals and use `return (limit - used) * 1` in the body.
  Go accepts the multiplication. GoProof points to the operator and
  leaves both goals `Unknown` (exit 2).

A misspelled name, a type mismatch or contradictory preconditions also
make a contract invalid. A Go type error instead gives `Error` during
package loading. See [diagnostics and exit codes](cli.md#exit-codes).

## Overflow on two targets

In [Allocate](../../examples/allocate/allocate.go), the three preconditions
give `0 <= used <= limit` and `amount >= 0`. The guard `amount > limit-used`
rejects a request by returning `used`. The difference fits in `int`. On the
other branch even an exact fit is accepted, and the sum fits because it
cannot exceed `limit`.

Replacing the guard with `used+amount > limit` moves the addition before
the bounds check. Go checks constant expressions for representability.
At run time, each `int` operation keeps the low 32 or 64 bits, interpreted
as a signed two's-complement value. Comparisons are signed. In a contract,
inputs and results still have their Go ranges, but literals, sums,
differences and negations use exact mathematical integers.

Try the changed guard on just one input. After installing the CLI, start
in an empty directory outside any Go workspace. The following POSIX shell
commands read the example from the Go module cache. Only the copy in
`width` gets the narrower preconditions.

```sh
# check prepare-width exit=0 expect=ok
go mod init example.org/overflow
go mod download github.com/iishabakaev/goproof@latest
src=$(go list -m -f '{{.Dir}}' github.com/iishabakaev/goproof@latest)
mkdir width
sed -e '5s/>= 0/== 2147483647/' -e '6s/>= used/== 2147483647/' \
    -e '7s/>= 0/== 1/' -e '13s/amount > limit-used/used+amount > limit/' \
    "$src/examples/allocate/allocate.go" > width/allocate.go
```

```sh
# check overflow32 exit=1 expect=overflow32
GOOS=linux GOARCH=386 CGO_ENABLED=0 \
    goproof -tags=demo -timeout=1m ./width
```

On 386 the exact sum is 2147483648. The guard sees −2147483648, takes
the false branch and returns that negative value at `17:2`. The goals
at `9:1` (lower bound) and `11:1` (unchanged usage on rejection) fail.
The upper bound still holds. The goal at `10:1` also holds because the
request exceeds the remaining capacity of zero.

```sh
# check same-input64 exit=0 expect=proven4-64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
    goproof -tags=demo -timeout=1m ./width
```

On amd64 the same sum fits. The function rejects the request and returns
2147483647. All four goals hold **for this input**. With the original
preconditions the changed guard fails at the maximum `int` on either target.
Similarly, `return x + 1` cannot guarantee `r == x + 1` for every `int`.
At the maximum input the return wraps to the minimum while the contract's
right side remains one above the maximum.

## Review the scope of a proof

Compare files, function names, preconditions and individual goals across
revisions for each build. Removing a goal can leave exit code 0. Tightening
a precondition can hide a defect, as the 64-bit example shows. Even an
implementation that always returns `used` meets both range bounds. Lines
10 and 11 specify acceptance and rejection using `!condition || consequence`.
Follow [Compare proof scope](cli.md#compare-proof-scope) to see how
two successful analyses can reveal a missing promise.

A proof covers the stated property, including the effects of overflow.
It gives no general guarantee against overflow and no conclusion about
unchecked callers, other builds, unselected code or compiled machine
code. It relies on Go loading and typing, GoProof's
model and the solver, without an independent proof certificate. Keep Go
tests for actual calls and check the promises against the intended behavior.
