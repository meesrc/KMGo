package core

import "testing"

func TestDialAddr(t *testing.T) {
	for _, c := range []struct {
		addr string
		port int
		want string
	}{
		{"192.168.1.10", 0, "192.168.1.10:24801"},
		{"192.168.1.10", 5000, "192.168.1.10:5000"},
		{"192.168.1.10:6000", 5000, "192.168.1.10:6000"},
		{"pc.lan", 70000, "pc.lan:24801"},
		{"fe80::1", 5000, "[fe80::1]:5000"},
		{"[fe80::1]", 5000, "[fe80::1]:5000"},
		{"[fe80::1]:6000", 5000, "[fe80::1]:6000"},
	} {
		if got := dialAddr(c.addr, c.port); got != c.want {
			t.Errorf("dialAddr(%q, %d) = %q, want %q", c.addr, c.port, got, c.want)
		}
	}
}
