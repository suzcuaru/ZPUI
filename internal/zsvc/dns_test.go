package zsvc

import "testing"

func TestDnsDecide(t *testing.T) {
	cases := []struct {
		name                       string
		enabled, applied, loopback bool
		want                       dnsAction
	}{
		{"disabled, no loopback", false, false, false, dnsActionNone},
		{"disabled, loopback left", false, false, true, dnsActionRestore},
		{"enabled, plain applied", true, true, false, dnsActionNone},
		{"enabled, nothing applied", true, false, false, dnsActionPlain},
		{"enabled, loopback only", true, false, true, dnsActionPlain},
		{"enabled, loopback plus plain", true, true, true, dnsActionPlain},
	}
	for _, c := range cases {
		if got := dnsDecide(c.enabled, c.applied, c.loopback); got != c.want {
			t.Errorf("%s: dnsDecide(%v, %v, %v) = %d, want %d",
				c.name, c.enabled, c.applied, c.loopback, got, c.want)
		}
	}
}
