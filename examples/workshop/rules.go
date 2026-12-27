package workshop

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

//proof:ensures ok == (!locked && (owner || editor))
func CanEdit(owner, editor, locked bool) (ok bool) {
	if locked {
		return false
	}
	return owner || editor
}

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

//proof:requires a <= b && c <= d
//proof:ensures ok == (a < b && c < d && a < d && c < b)
func Overlap(a, b, c, d int) (ok bool) {
	if a == b || c == d {
		return false
	}
	return a < d && c < b
}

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

//proof:requires a >= 0 && b >= 0 && gap >= 0
//proof:ensures ok == (a+b >= gap)
func CanSpan(a, b, gap int) (ok bool) {
	return a >= gap-b
}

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
