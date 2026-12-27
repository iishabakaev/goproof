package seats

import "testing"

func TestTicket(t *testing.T) {
	q := []Request{{Group, 3}}
	for k, want := range []int{798, 799, 800, 0} {
		seat, left, booked := Ticket(q, 3, k)
		if seat != want || left != 0 || !booked {
			t.Errorf("k=%d: got (%d, %d, %t), want (%d, 0, true)",
				k, seat, left, booked, want)
		}
	}
}

func TestEmpty(t *testing.T) {
	seat, left, booked := Ticket([]Request{}, 3, 0)
	if seat != 0 || left != 3 || booked {
		t.Errorf("empty request: got (%d, %d, %t)", seat, left, booked)
	}
}

func TestRefusal(t *testing.T) {
	for _, q := range [][]Request{
		nil, {}, {{Group, 1}, {Group, 1}},
		{{"other", 2}}, {{Group, -1}}, {{Group, 0}}, {{Group, 3}},
	} {
		if len(q) == 1 {
			if n, ok := Size(q[0], 2); n != 0 || ok {
				t.Errorf("Size(%v, 2) = (%d, %t), want (0, false)", q[0], n, ok)
			}
		}
		seat, left, booked := Ticket(q, 2, 0)
		if seat != 0 || left != 2 || booked {
			t.Errorf("Ticket(%v, 2, 0) = (%d, %d, %t), want (0, 2, false)",
				q, seat, left, booked)
		}
	}
}

func TestSeatBounds(t *testing.T) {
	for _, tt := range []struct {
		free, size, k int
		seat, left    int
	}{
		{800, 1, 0, 1, 799},
		{800, 800, 799, 800, 0},
		{5, 2, 1, 797, 3},
		{5, 2, -1, 0, 3},
		{5, 2, 2, 0, 3},
	} {
		q := []Request{{Group, tt.size}}
		seat, left, booked := Ticket(q, tt.free, tt.k)
		if seat != tt.seat || left != tt.left || !booked {
			t.Errorf("Ticket(%v, %d, %d) = (%d, %d, %t), want (%d, %d, true)",
				q, tt.free, tt.k, seat, left, booked, tt.seat, tt.left)
		}
	}
}
