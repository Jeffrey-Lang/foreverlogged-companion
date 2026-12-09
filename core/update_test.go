package core

import "testing"

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v1.2.0", "1.1.0", true}, {"1.10.0", "1.9.3", true}, {"1.1.0", "1.1.0", false},
		{"v1.0.9", "1.1.0", false}, {"2", "1.9.9", true}, {"1.1", "1.1.0", false}, {"garbage", "1.0.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
