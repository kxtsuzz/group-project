package main

import "testing"

func TestLocalWebAddress(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		set  bool
		want string
	}{
		{"", false, "127.0.0.1:8787"},
		{"1", true, "127.0.0.1:1"},
		{"09011", true, "127.0.0.1:9011"},
		{"65535", true, "127.0.0.1:65535"},
	} {
		got, err := localWebAddress(tc.raw, tc.set, "", false)
		if err != nil || got != tc.want {
			t.Errorf("localWebAddress(%q, %t) = %q, %v; want %q", tc.raw, tc.set, got, err, tc.want)
		}
	}
	for _, raw := range []string{"", "0", "65536", "-9", "+09", " 9", "9 ", "0.0.0.0:80", "127.0.0.1:80", "9/"} {
		if got, err := localWebAddress(raw, true, "", false); err == nil || got != "" {
			t.Errorf("unexpected address for invalid port %q: %q, %v", raw, got, err)
		}
	}
}

func TestLocalWebAddressIP(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "127.0.0.2"} {
		addr, err := localWebAddress("9012", true, ip, true)
		if err != nil || addr != ip+":9012" {
			t.Errorf("allowed IP %q: %q %v", ip, addr, err)
		}
	}
	for _, ip := range []string{"", "127.0.0.3", "localhost", "0.0.0.0", "192.168.1.1", "::1", " 127.0.0.2"} {
		if addr, err := localWebAddress("", false, ip, true); err == nil || addr != "" {
			t.Errorf("unexpected address for invalid IP %q: %q, %v", ip, addr, err)
		}
	}
}
