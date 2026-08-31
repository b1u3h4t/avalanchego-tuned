package ethapi

import "testing"

func TestCallManyItemParallelism(t *testing.T) {
	cases := []struct {
		n, wantMin, wantMax int
	}{
		{0, 1, 1},
		{1, 1, 1},
		{2, 2, 2},
		{4, 2, 8},
		{100, 2, 8},
	}
	for _, tc := range cases {
		got := callManyItemParallelism(tc.n)
		if got < tc.wantMin || got > tc.wantMax {
			t.Fatalf("callManyItemParallelism(%d)=%d want [%d,%d]", tc.n, got, tc.wantMin, tc.wantMax)
		}
	}
}
