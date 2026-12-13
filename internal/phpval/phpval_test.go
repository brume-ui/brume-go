package phpval

import "testing"

func TestTrims(t *testing.T) {
	cases := []struct{ in, php, js string }{
		{" \t\n\r\x00\x0bx\x0b\x00 ", "x", "\x00\x0bx\x0b\x00"},
		{"\u00a0\u3000x\ufeff\u2028", "\u00a0\u3000x\ufeff\u2028", "x"},
		{"\fx\f", "\fx\f", "x"},
		{"\u1680\u2000\u200ax\u202f\u205f", "\u1680\u2000\u200ax\u202f\u205f", "x"},
		{"\u200bx", "\u200bx", "\u200bx"}, // zero-width space is not ECMAScript whitespace
		{"", "", ""},
	}
	for _, c := range cases {
		if got := PHPTrim(c.in); got != c.php {
			t.Errorf("PHPTrim(%q) = %q, want %q", c.in, got, c.php)
		}
		if got := JSTrim(c.in); got != c.js {
			t.Errorf("JSTrim(%q) = %q, want %q", c.in, got, c.js)
		}
	}
}

// The cases follow PHP 8's filter_var(FILTER_VALIDATE_IP) (ext/filter/logical_filters.c).
func TestFilterIP(t *testing.T) {
	cases := []struct {
		in     string
		v4, v6 bool
	}{
		{"10.0.0.1", true, false},
		{"0.0.0.0", true, false},
		{"255.255.255.255", true, false},
		{"256.0.0.1", false, false},
		{"010.0.0.1", false, false},
		{"1.00.0.1", false, false},
		{"1.2.3", false, false},
		{"1.2.3.4.5", false, false},
		{"1.2.3.4.", false, false},
		{"1..3.4", false, false},
		{"1.2.3.1234", false, false},
		{"10.0.0.0/8", false, false},
		{"10.0.0.1:80", false, false},
		{" 1.2.3.4", false, false},
		{"localhost", false, false},
		{"", false, false},
		{"::", false, true},
		{"::1", false, true},
		{"1::", false, true},
		{"FE80::1", false, true},
		{"2001:db8::8a2e:370:7334", false, true},
		{"2001:0db8:0000:0000:0000:ff00:0042:8329", false, true},
		{"1:2:3:4:5:6:7:8", false, true},
		{"1:2:3:4:5:6:7:8:9", false, false},
		{"1:2:3:4:5:6:7", false, false},
		{"1::2::3", false, false},
		{":1::2", false, false},
		{"1:2:", false, false},
		{"12345::", false, false},
		{"fe80::1%eth0", false, false},
		{"[::1]", false, false},
		{"::ffff:1.2.3.4", false, true},
		{"::1.2.3.4", false, true},
		{"1:2:3:4:5:6:1.2.3.4", false, true},
		{"1:2:3:4:5:6:7:1.2.3.4", false, false},
		{"::ffff:01.2.3.4", false, false},
		{"::ffff:1.2.3", false, false},
		{"1.2.3.4::", false, false},
	}
	for _, c := range cases {
		if got := FilterIP(c.in, true, false); got != c.v4 {
			t.Errorf("FilterIP(%q, v4) = %v", c.in, got)
		}
		if got := FilterIP(c.in, false, true); got != c.v6 {
			t.Errorf("FilterIP(%q, v6) = %v", c.in, got)
		}
		if got := FilterIP(c.in, true, true); got != (c.v4 || c.v6) {
			t.Errorf("FilterIP(%q, any) = %v", c.in, got)
		}
	}
}
