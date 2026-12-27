# Ten Go contract examples

Pick a rule and predict which promise a small edit will break.
Run `goproof .` to find out. Each example stands on its own.
[Set up a scratch package](#run-a-case) once.

- **First contracts** · [Clamp a percentage](#1-percentages) ·
  [Count free seats](#2-seats) · [Control editing](#3-edit-access)
- **Conflicting rules** · [Prioritize order states](#4-order-status) ·
  [Test for overlap](#5-time-slots) · [Keep a reserve](#6-reserve-stock)
- **Boundaries** · [Compare a sum on two targets](#7-integer-overflow) ·
  [Split a request](#8-backup-stock)
- **Advanced** · [Prevent skipped stages](#9-review-stages) ·
  [Apply quotas and roll back](#10-batch-sizing)

## Run a case

Use Go 1.26+ and put [the CLI with Z3 included](quickstart.md#single-file-cli-with-z3)
on `PATH` as `goproof`. With [Go and Z3](quickstart.md#1-set-up-go-and-z3)
already on `PATH`, you can also install the smaller CLI.

<!-- # check install exit=0 expect=ok -->
```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
```

In an empty directory outside a Go workspace, start a package in a POSIX
shell. You only need this step once.

<!-- # check prepare-workshop exit=0 expect=ok -->
```sh
go mod init example.org/workshop
printf 'package workshop\n\n' > rules.go
```

Paste any function below into `rules.go` after the package line, including
its comments. Keep each `//proof:` directive on one source line even if it
wraps on screen. To try all ten, use the complete
[source](../../examples/workshop/rules.go) as `rules.go`. Run this command
before each edit, after the edit and again after the fix.

<!-- # check rules exit=0 expect=workshop -->
```sh
goproof .
```

1. **Start with the rule.** Which inputs can the caller guarantee?
   `requires` narrows the proof to those inputs. Go ignores the comments.
   If a function must reject a bad request, keep it in scope and write
   a branch for it.
2. **Check both outcomes.** Give each promise its own `ensures` line.
   Read `!A || B` as “if A, then B”. For a yes-or-no decision, `ok == A`
   requires acceptance whenever A holds and rejection otherwise.
3. **Change only the body.** With all ten originals, look for 37 `Proven`
   goals and `open=0`. After each edit below, expect `Violated`. Find
   the broken `ensures`, follow the branch decisions to the `return` and
   compare its value with the rule. The solver may choose another input.
   [Replay a specific call](#replay-a-failure) to check the numbers here.
   Restore the original and check for `Proven` before moving on.

| Result | Meaning for one example |
| --- | --- |
| `Proven` | All promises hold on every allowed input for this build (exit 0). |
| `Violated` | GoProof confirmed an input and a path that break a promise (exit 1). |
| `Unknown` | A goal remains open, for example after a timeout or for [unsupported Go](contracts.md#expressions-and-go-bodies) (exit 2). |
| `Invalid` | The contract needs fixing, for example if its preconditions contradict each other (exit 3). |

See [exit codes](cli.md#exit-codes) for mixed results. Keep
[Go tests](../../examples/workshop/rules_test.go) for actual calls, input
validation and interactions with the rest of the program.

## 1. Percentages

A meter clips values below zero to 0 and above 100 to 100. It must
preserve every reading in between, including the endpoints. Accept all
`int` inputs so both corrections are part of the proof.

```go
//proof:ensures 0 <= p && p <= 100
//proof:ensures x >= 0 || p == 0
//proof:ensures x <= 100 || p == 100
//proof:ensures x < 0 || x > 100 || p == x
func Percent(x int) (p int) {
	if x < 0 {
		return 0
	}
	if x > 100 {
		return 100
	}
	return x
}
```

**Try a weak contract.** Keep just the first goal and replace the entire
body with `return 0`. [Run the check](#run-a-case). The range is `Proven`
even though the meter loses every positive reading.

Restore the example, then change just `return x` to `return 0`.
`Percent(42)` gives 0 instead of 42. The first three promises still hold.
The last one forces the original value when neither clipping branch runs.

## 2. Seats

A room has a nonnegative seat count and a nonnegative booking count.
Overbooking is possible. Report zero free seats in that case. Otherwise
booked and free seats must account for the whole room.

```go
//proof:requires seats >= 0 && booked >= 0
//proof:ensures free >= 0
//proof:ensures booked > seats || free+booked == seats
//proof:ensures booked <= seats || free == 0
func SeatsLeft(seats, booked int) (free int) {
	if booked > seats {
		return 0
	}
	return seats - booked
}
```

Change `return 0` to `return booked - seats`. With `SeatsLeft(8, 10)`,
the two excess bookings become 2 free seats instead of 0. The sign check
passes. The final promise distinguishes a waiting list from vacancies.
[Check again](#run-a-case) with the zero return restored.

## 3. Edit access

An unlocked document accepts an owner or an editor. A lock blocks both.
Write the complete permission rule as one Boolean equality.

```go
//proof:ensures ok == (!locked && (owner || editor))
func CanEdit(owner, editor, locked bool) (ok bool) {
	if locked {
		return false
	}
	return owner || editor
}
```

Change `if locked` to `if locked && !owner`.
`CanEdit(true, false, true)` now returns `true` instead of `false`.
The owner bypasses the lock. Testing the lock first, independently of
the roles, closes that path. [Check both directions](#run-a-case).
An implementation that denies everyone also fails for an unlocked editor.

## 4. Order status

An order screen combines three flags that can arrive together. Show
cancelled (3) ahead of sent (2), sent ahead of paid (1), and pending (0)
when none applies. Each goal says which higher priorities must be absent
for a flag to decide the display.

```go
//proof:ensures !cancelled || state == 3
//proof:ensures cancelled || !sent || state == 2
//proof:ensures cancelled || sent || !paid || state == 1
//proof:ensures cancelled || sent || paid || state == 0
func Order(paid, sent, cancelled bool) (state int) {
	if cancelled {
		return 3
	}
	if sent {
		return 2
	}
	if paid {
		return 1
	}
	return 0
}
```

Change `if cancelled` to `if cancelled && !sent`.
`Order(true, true, true)` shows 2 instead of 3. Cancellation must win
even after dispatch. The first goal has no exception for `sent`.
[Verify the fix](#run-a-case) without excluding this combination.

## 5. Time slots

Two bookings occupy half-open intervals `[a, b)` and `[c, d)`. Sharing
an endpoint is fine. An empty booking occupies no time, even in the middle
of a longer one. Ordered endpoints allow equal endpoints.

```go
//proof:requires a <= b && c <= d
//proof:ensures ok == (a < b && c < d && a < d && c < b)
func Overlap(a, b, c, d int) (ok bool) {
	if a == b || c == d {
		return false
	}
	return a < d && c < b
}
```

The two strict comparisons rule out touching intervals. They both hold
for `[1, 5)` and `[3, 3)`, so the empty-slot check matters too.

### Replay a failure

Start with the original `Overlap` in the [scratch package](#run-a-case).
The following commands save a clean copy, change `if a == b || c == d`
to `if a == b` and add a temporary precondition to select
`Overlap(1, 5, 3, 3)`. Run each block separately.

<!-- # check break-overlap exit=0 expect=ok -->
```sh
cp rules.go rules.clean
sed -e 's/if a == b || c == d/if a == b/' \
    -e '/^func Overlap/i\
//proof:requires a == 1 && b == 5 && c == 3 && d == 3
' rules.clean > rules.go
```

<!-- # check empty-slot exit=1 expect=empty-slot -->
```sh
goproof .
```

Expect `Violated`. The guard `a == b` is false. The last return gives
`true` instead of `false` because 1 is below 3 and 3 is below 5. To see
the compiled function make the same mistake, save this as `rules_test.go`.

```go
package workshop

import "testing"

func TestOverlap(t *testing.T) {
	if got := Overlap(1, 5, 3, 3); got {
		t.Errorf("Overlap(1, 5, 3, 3) = %t, want false", got)
	}
}
```

<!-- # check replay-slot exit=1 expect=slot-failure -->
```sh
go test -count=1 .
```

Look for `Overlap(1, 5, 3, 3) = true, want false`. Restore the second
empty-slot check and remove the temporary equality by restoring the file.
The test should pass and the proof should cover all ordered pairs again.

<!-- # check restore-rules exit=0 expect=workshop -->
```sh
cp rules.clean rules.go
go test -count=1 .
goproof .
```

## 6. Reserve stock

The warehouse starts at or above its safety floor. Only a positive
withdrawal that leaves at least that floor may reduce stock. A negative
request must leave stock unchanged, so there is no `requires cost >= 0`.

```go
//proof:requires 0 <= floor && floor <= stock
//proof:ensures floor <= left && left <= stock
//proof:ensures (left < stock) == (cost > 0 && cost <= stock-floor)
//proof:ensures left == stock || left+cost == stock
func Withdraw(stock, floor, cost int) (left int) {
	if cost <= 0 || cost > stock-floor {
		return stock
	}
	return stock - cost
}
```

Change `cost > stock-floor` to `cost >= stock-floor` in the guard.
`Withdraw(10, 4, 6)` leaves 10 instead of 4. The bounds hold, but the
second goal requires a decrease on an exact fit. The third fixes its size.
Restore `>` and [rerun the proof](#run-a-case).

## 7. Integer overflow

Can two lengths span a gap? The mathematical rule compares the sum with
the gap. Rearrange it in Go so even the intermediate value fits. With
nonnegative lengths, `gap-b` lies between `-MaxInt` and `MaxInt`.

```go
//proof:requires a >= 0 && b >= 0 && gap >= 0
//proof:ensures ok == (a+b >= gap)
func CanSpan(a, b, gap int) (ok bool) {
	return a >= gap-b
}
```

In your [scratch package](#run-a-case), run the host CLI once per target.
Then replace `return a >= gap-b` with `return a+b >= gap` and repeat
both commands.

<!-- # check span386 exit=0 expect=workshop -->
```sh
GOOS=linux GOARCH=386 CGO_ENABLED=0 goproof .
```

<!-- # check span64 exit=0 expect=workshop -->
```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 goproof .
```

Both targets give `Proven` for the original and `Violated` for the edit.
At `CanSpan(MaxInt, 1, MaxInt)` the exact answer is `true`. The Go sum
wraps to the most negative `int`, giving `false`. Use `math.MaxInt` in a
Go test. For a temporary `requires`, use decimal literals.

| Target | Maximum `int` |
| --- | --- |
| linux/386 | 2147483647 |
| linux/amd64 | 9223372036854775807 |

For example, add `//proof:requires a == 2147483647 && b == 1 && gap == 2147483647`
directly above `func` in the edited version. Only 386 fails on that
specific call. [Contract arithmetic](contracts.md#overflow-on-two-targets)
keeps the exact sum 2147483648 on both targets. Remove the pin and restore
the subtraction before checking the full input range again.

## 8. Backup stock

A shop must fill an order completely or decline it. Return how many units
to take from the backup store. Return 0 when local stock suffices. If
local stock falls short, take just the shortfall when splitting is allowed
and the whole order otherwise. Return −1 if the plan cannot be filled.

```go
//proof:requires need > 0 && local >= 0 && spare >= 0
//proof:ensures -1 <= take && take <= spare
//proof:ensures (take == 0) == (need <= local)
//proof:ensures take <= 0 || !split || local+take == need
//proof:ensures take <= 0 || split || take == need
//proof:ensures take != -1 || (need > local && need > spare)
//proof:ensures take != -1 || !split || need > local+spare
func Backup(need, local, spare int, split bool) (take int) {
	if need <= local {
		return 0
	}
	if split {
		if need-local <= spare {
			return need - local
		}
	} else if need <= spare {
		return need
	}
	return -1
}
```

Change `return need - local` to `return need`.
`Backup(5, 3, 6, true)` draws 5 instead of 2. The backup has enough,
so its capacity check passes. The split rule catches the surplus because
`3+5 != 5`. Subtracting local stock gives exactly the shortfall.

[Check the refusal rules](#run-a-case) too. With 3 local units and 2
spare, an order for 5 must succeed when splitting is allowed. Without
splitting, each store falls short. The last two goals make a refusal
justify itself, so always returning −1 would fail.

## 9. Review stages

A draft (0) needs review before publication. A reviewed item (1) can
be published (2). Advance at most one stage per call, even when review and
publication are requested together. A veto resets an unpublished item
to draft. Publication is final.

```go
//proof:requires 0 <= step && step <= 2
//proof:ensures 0 <= next && next <= 2
//proof:ensures next <= step+1
//proof:ensures step != 2 || next == 2
//proof:ensures step == 2 || !veto || next == 0
//proof:ensures step != 0 || veto || (next == 1) == review
//proof:ensures step != 1 || veto || next >= 1
//proof:ensures step != 1 || veto || (next == 2) == publish
func Advance(step int, review, publish, veto bool) (next int) {
	if step == 2 {
		return 2
	}
	if veto {
		return 0
	}
	if step == 1 && publish {
		return 2
	}
	if review {
		return 1
	}
	return step
}
```

Change `if step == 1 && publish` to `if publish`.
`Advance(0, true, true, false)` returns 2 instead of 1. Two goals fail
on that call. The item skips a stage and the draft ignores a successful
review. Check the stage **at entry** to decide whether publication is
allowed. A second call from stage 1 can publish.

[Run the check](#run-a-case) with all three stages in scope. The first
two goals constrain every transition. The remaining goals settle terminal
states, competing events and what happens when no event applies.

## 10. Batch sizing

A job can use between `low` and `high` workers. Start the largest possible
batch. A rush job can exceed its team quota, but a hold stops every job.
If the minimum cannot be met, roll back the entire reservation. Return
the free count after this decision.

Break the rule into three questions before writing branches.

1. **How much may change?** The grant is `free-left`. Bound it by the pool,
   the request and, for ordinary jobs, the quota.
2. **When must it change?** A hold or a shortage leaves the pool untouched.
   Every feasible job must start. A grant below the minimum is forbidden.
3. **What makes the grant maximal?** A successful batch must hit a limit.
   It consumes the pool, reaches `high` or uses the entire applicable
   quota. A rush job cannot use the quota as a reason to stop early.

```go
//proof:requires free >= 0 && quota >= 0
//proof:requires 0 < low && low <= high
//proof:ensures 0 <= left && left <= free
//proof:ensures free-left <= high
//proof:ensures rush || free-left <= quota
//proof:ensures left == free || free-left >= low
//proof:ensures !hold || left == free
//proof:ensures left < free || hold || free < low || (!rush && quota < low)
//proof:ensures left == free || left == 0 || free-left == high || (!rush && free-left == quota)
func Batch(free, quota, low, high int, rush, hold bool) (left int) {
	if hold || free < low || (!rush && quota < low) {
		return free
	}
	if !rush && quota < high && quota < free {
		return free - quota
	}
	if high < free {
		return free - high
	}
	return 0
}
```

Remove `|| (!rush && quota < low)` from the first guard.
`Batch(8, 2, 3, 6, false, false)` leaves 6 instead of 8. The quota branch
takes two workers for a job that needs three. The fourth goal catches the
partial reservation. Checking the minimum before subtracting keeps all
eight workers available.

[Run the check](#run-a-case) after restoring the guard. Use the same
numbers to test the exceptions. With `rush` alone, six workers start
and two remain. With both flags set, the hold wins and all eight remain.
The proof covers the returned count. Test the caller separately to check
that it actually commits or rolls back the reservation.

When adapting a rule, [compare proof scope](cli.md#compare-proof-scope)
to catch a lost promise or a temporary restriction left in place.
