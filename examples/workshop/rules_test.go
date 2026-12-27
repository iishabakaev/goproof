package workshop

import (
	"math"
	"testing"
)

func TestOverlap(t *testing.T) {
	if got := Overlap(1, 5, 3, 3); got {
		t.Errorf("Overlap(1, 5, 3, 3) = %t, want false", got)
	}
}

func TestRules(t *testing.T) {
	check := func(name string, got, want any) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}

	check("Percent", Percent(42), 42)
	check("below zero", Percent(math.MinInt), 0)
	check("above 100", Percent(101), 100)
	check("SeatsLeft", SeatsLeft(8, 10), 0)
	check("sold out", SeatsLeft(8, 8), 0)
	check("room", SeatsLeft(8, 5), 3)
	check("CanEdit", CanEdit(true, false, true), false)
	check("editor", CanEdit(false, true, false), true)
	check("visitor", CanEdit(false, false, false), false)
	check("Order", Order(true, true, true), 3)
	check("sent", Order(false, true, false), 2)
	check("paid", Order(true, false, false), 1)
	check("pending", Order(false, false, false), 0)
	check("touching", Overlap(1, 5, 5, 6), false)
	check("shared slot", Overlap(1, 5, 4, 6), true)
	check("Withdraw", Withdraw(10, 4, 6), 4)
	check("negative cost", Withdraw(10, 4, -1), 10)
	check("below floor", Withdraw(10, 4, 7), 10)
	check("CanSpan", CanSpan(math.MaxInt, 1, math.MaxInt), true)
	check("too short", CanSpan(2, 1, 4), false)
	check("Backup", Backup(5, 3, 6, true), 2)
	check("local only", Backup(3, 3, 6, true), 0)
	check("spare only", Backup(5, 3, 6, false), 5)
	check("split forbidden", Backup(5, 3, 2, false), -1)
	check("both short", Backup(6, 3, 2, true), -1)
	check("Advance", Advance(0, true, true, false), 1)
	check("veto wins", Advance(1, false, true, true), 0)
	check("publish", Advance(1, false, true, false), 2)
	check("terminal", Advance(2, false, false, true), 2)
	check("Batch", Batch(8, 2, 3, 6, false, false), 8)
	check("quota binds", Batch(8, 3, 3, 6, false, false), 5)
	check("rush", Batch(8, 2, 3, 6, true, false), 2)
	check("hold wins", Batch(8, 2, 3, 6, true, true), 8)
	check("pool binds", Batch(3, 8, 3, 6, false, false), 0)
	check("too few", Batch(2, 8, 3, 6, true, false), 2)
}
