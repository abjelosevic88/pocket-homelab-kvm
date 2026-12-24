package hid

import "testing"

func TestPointerCoordinates(t *testing.T) {
	for _, test := range []struct {
		fraction float64
		want     int
	}{
		{-0.01, 0}, {0, 0}, {0.5, 16384}, {1, 32767}, {1.01, 32767},
	} {
		if got := clamp16(test.fraction); got != test.want {
			t.Errorf("%g mapped to %d, want %d", test.fraction, got, test.want)
		}
	}
}
