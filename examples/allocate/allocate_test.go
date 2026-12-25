package allocate

import (
	"math"
	"testing"
)

func TestAllocate(t *testing.T) {
	tests := []struct {
		used, limit, amount int
		want                int
	}{
		{8, 10, 2, 10},
		{8, 10, 5, 8},
		{8, 10, 0, 8},
		{0, 0, 0, 0},
		{0, math.MaxInt, math.MaxInt, math.MaxInt},
		{math.MaxInt, math.MaxInt, 1, math.MaxInt},
	}
	for _, tt := range tests {
		if got := Allocate(tt.used, tt.limit, tt.amount); got != tt.want {
			t.Errorf("Allocate(%d, %d, %d) = %d, want %d", tt.used, tt.limit, tt.amount, got, tt.want)
		}
	}
}
