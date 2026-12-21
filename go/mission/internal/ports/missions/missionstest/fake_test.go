package missionstest

import "testing"

func TestFakeConformance(t *testing.T) {
	Run(t, func(t *testing.T) (Stores, func(*testing.T) Stores) {
		f := NewFake()
		s := Stores{f, f, f, f}
		return s, func(*testing.T) Stores { return s }
	})
}
