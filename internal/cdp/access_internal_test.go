package cdp

import "testing"

// A name given with WithAddr is one the user chose, so it is let through.
func TestHostAllowedConfiguredName(t *testing.T) {
	tests := []struct {
		addr, host string
		want       bool
	}{
		{"uzura.internal:9222", "uzura.internal:9222", true},
		{"uzura.internal:9222", "UZURA.internal", true},
		{"uzura.internal:9222", "evil.example:9222", false},
		{":9222", "evil.example:9222", false},
		{":9222", "", false},
		{"0.0.0.0:9222", "192.0.2.10:9222", true},
	}
	for _, tt := range tests {
		s := NewServer(WithAddr(tt.addr))
		if got := s.hostAllowed(tt.host); got != tt.want {
			t.Errorf("listening on %q, host %q: allowed = %v, want %v", tt.addr, tt.host, got, tt.want)
		}
	}
}
