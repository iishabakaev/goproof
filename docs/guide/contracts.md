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

1. **Are the preconditions consistent?** At least one input must satisfy
   all `requires` lines together. Contradictory preconditions are `Invalid`.
2. **Does every allowed input reach a return?** GoProof enumerates the
   paths through the function and checks that they cover all allowed inputs.
3. **Can a return break a promise?** For each `ensures` line, GoProof
   asks Z3 for a violating input on each path. It checks a counterexample
   against the source before reporting `Violated`. A goal is `Proven`
   only when GoProof rules out a violation on every path.

If a check runs out of time or exceeds the [path limit](cli.md#path-limit),
unresolved goals stay `Unknown`.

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
| `//proof:ensures` | Parameters and the named result (`left` above) | A contract with only preconditions is `Invalid`. |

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
without separators or leading zeros except for `0` itself. Boolean
literals are `true` and `false`. Operators follow Go precedence, highest
first.

1. Unary `-` negates an integer. `!` inverts a Boolean.
2. Binary `+` and `-` add and subtract integers.
3. `<`, `<=`, `>` and `>=` compare integers. `==` and `!=` compare two
   integers or two Booleans. All comparisons give a Boolean.
4. `&&` requires both Boolean operands to be true.
5. `||` requires at least one Boolean operand to be true.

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
It gives no general guarantee against overflow, no check that callers
meet the preconditions and no conclusion about other builds, unselected
code or compiled machine code. It relies on Go loading and typing, GoProof's
model and the solver, without an independent proof certificate. Keep Go
tests for actual calls and check the promises against the intended behavior.
