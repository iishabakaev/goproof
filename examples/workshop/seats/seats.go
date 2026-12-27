package seats

const Group = "group"

type Request struct {
	Kind string
	Size int
}

//proof:requires 0 <= free && free <= 800
//proof:ensures ok == (r.Kind == Group && r.Size > 0 && r.Size <= free)
//proof:ensures !ok || count == r.Size
//proof:ensures ok || count == 0
func Size(r Request, free int) (count int, ok bool) {
	if r.Kind != Group || r.Size <= 0 || r.Size > free {
		return 0, false
	}
	return r.Size, true
}

//proof:requires 0 <= free && free <= 800
//proof:ensures booked == (len(q) == 1 && q[0].Kind == Group && q[0].Size > 0 && q[0].Size <= free)
//proof:ensures !booked || (len(q) == 1 && left+q[0].Size == free)
//proof:ensures booked || (left == free && seat == 0)
//proof:ensures !booked || len(q) != 1 || k < 0 || k >= q[0].Size || seat == 801-free+k
//proof:ensures !booked || len(q) != 1 || (0 <= k && k < q[0].Size) || seat == 0
func Ticket(q []Request, free, k int) (seat, left int, booked bool) {
	if len(q) != 1 {
		return 0, free, false
	}
	n, ok := Size(q[0], free)
	if !ok {
		return 0, free, false
	}
	first := 801 - free
	tickets := make([]int, n)
	for i := range tickets {
		tickets[i] = first + i
	}
	if k < 0 || k >= len(tickets) {
		return 0, free - n, true
	}
	return tickets[k], free - n, true
}
