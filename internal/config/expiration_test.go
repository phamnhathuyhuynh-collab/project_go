package config

import (
	"testing"
	"time"
)

func TestLoadExpiration(t *testing.T) {
	for _, tc := range []struct {
		name, ttl, interval   string
		wantTTL, wantInterval time.Duration
		invalid               bool
	}{
		{"defaults", "", "", 5 * time.Minute, 250 * time.Millisecond, false},
		{"demo", "5s", "100ms", 5 * time.Second, 100 * time.Millisecond, false},
		{"zero", "0s", "", 0, 0, true},
		{"negative", "-1s", "", 0, 0, true},
		{"invalid", "five", "", 0, 0, true},
		{"too long", "25h", "", 0, 0, true},
		{"too short interval", "", "1ms", 0, 0, true},
		{"submicrosecond", "1.000000001s", "", 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RESERVATION_TTL", tc.ttl)
			t.Setenv("EXPIRATION_INTERVAL", tc.interval)
			got, err := LoadExpiration()
			if (err != nil) != tc.invalid {
				t.Fatalf("erreur=%v", err)
			}
			if !tc.invalid && (got.TTL != tc.wantTTL || got.Interval != tc.wantInterval) {
				t.Fatalf("configuration=%+v", got)
			}
		})
	}
}
