# Writing contracts

Each `ensures` line gives GoProof one goal. For a proof, at least one input
must satisfy all `requires` lines together. Every such input must lead to a
normal return that satisfies the goal, on the [selected build](cli.md).

```go
//proof:requires x >= 0
//proof:ensures r >= 0
//proof:ensures r == x
func Identity(x int) (r int) { return x }
```

## Placement and scope

Put each directive on its own line in the documentation comment directly
above `func`. A line containing just `//` keeps the group together. An empty
source line separates it. Use the exact case and prefix shown above, with
a space or tab after the keyword. Write one Boolean expression on the rest
of the line, without a trailing comment.

Both LF and CRLF line endings are valid. A carriage return (`\r`) anywhere
else in a directive makes the entire function's contract `Invalid`. GoProof
reports the byte position of the first such character in the directive.

| Directive | Names in scope | If omitted |
| --- | --- | --- |
| `//proof:requires` | Named parameters at entry | All inputs of the declared types are allowed. |
| `//proof:ensures` | Parameters at return and the named result (`r` above) | A contract with only preconditions is `Invalid`. |

Order does not matter. All preconditions apply to every goal. Parameters
cannot change in supported bodies. Use the result's actual name from the
signature. Local and package names are unavailable. Signature names take
precedence over the Boolean constants `true` and `false`.

Detached directives, directives inside a body, after code or at the start
of a block comment, unknown keywords, `// proof:` and `//go:ensures` or
`//go:requires` are invalid. An unrelated prefix such as `//prof:` can pass
as plain text. A function without directives is `Skipped`.

## Expressions and Go bodies

Use parentheses to group expressions. Integer literals are decimal digits
without separators or leading zeros except for `0` itself. The operators
below follow Go precedence, highest first.

| Operators | Operands and result |
| --- | --- |
| Unary `-`, `!` | Negate an integer or invert a Boolean, respectively. |
| Binary `+`, `-` | Two integers give an integer. |
| `<`, `<=`, `>`, `>=`, `==`, `!=` | Ordering requires integers. Equality accepts two integers or two Booleans. All comparisons give a Boolean. |
| `&&` | Two Booleans give their conjunction. |
| `\|\|` | Two Booleans give their disjunction. |

Use an ordinary function with a body, named parameters and exactly one
named result. Use only the built-in types `int` and `bool`. Blank names
(`_`), aliases, methods, type parameters and variadic arguments are unsupported.

The body may contain blocks, nested `if` statements without initializers,
optional `else` branches and explicit `return expression` statements.
Use the same literals and operators with input parameters. Reading the
result variable, accessing external state, declaring locals, assigning,
looping, calling functions (including `panic`), converting types and using
`defer` are unsupported, even in unreachable branches.

### Invalid contract or unsupported Go?

For example, compare these two edits to `Identity`.

* Change the second goal to `//proof:ensures r == x * 1`. The contract
  parser rejects `*`. The whole contract is `Invalid` (exit 3).
* Keep the original goals and change the body to `{ return x * 1 }`.
  Go accepts the multiplication. GoProof points to the operator in the
  body and leaves both goals `Unknown` (exit 2).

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

Try the changed guard on just one input. Run these blocks in order in a
fresh disposable copy of the repository, from its root, with Go and Z3
on `PATH` as in the [build instructions](../../README.md#build-and-check-allocate).
Only the copy in `width` gets the narrower preconditions.

```sh
# check prepare-width exit=0 expect=ok
CGO_ENABLED=0 go build -o goproof ./cmd/goproof
mkdir width
sed -e '5s/>= 0/== 2147483647/' -e '6s/>= used/== 2147483647/' \
    -e '7s/>= 0/== 1/' -e '13s/amount > limit-used/used+amount > limit/' \
    examples/allocate/allocate.go > width/allocate.go
```

```sh
# check overflow32 exit=1 expect=overflow32
GOOS=linux GOARCH=386 CGO_ENABLED=0 ./goproof -tags=demo -timeout=1m ./width
```

On 386 the exact sum is 2147483648. The guard sees −2147483648, takes
the false branch and returns that negative value at `17:2`. The goals
at `9:1` (lower bound) and `11:1` (unchanged usage on rejection) fail.
The upper bound still holds. The goal at `10:1` also holds because the
request exceeds the remaining capacity of zero.

```sh
# check same-input64 exit=0 expect=proven4-64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 ./goproof -tags=demo -timeout=1m ./width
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
It gives no general guarantee against overflow, no check that callers
meet the preconditions and no conclusion about other builds, unselected
code or compiled machine code. It relies on Go loading and typing, GoProof's
model and the solver, without an independent proof certificate. Keep Go
tests for actual calls and check the promises against the intended behavior.
