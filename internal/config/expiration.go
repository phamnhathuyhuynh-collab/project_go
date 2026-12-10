package config

import (
	"fmt"
	"time"
)

type ExpirationConfig struct {
	TTL      time.Duration
	Interval time.Duration
}

func LoadExpiration() (ExpirationConfig, error) {
	var c ExpirationConfig
	for _, p := range []struct {
		key, fallback string
		min, max      time.Duration
		dest          *time.Duration
	}{
		{"RESERVATION_TTL", "5m", time.Millisecond, 24 * time.Hour, &c.TTL},
		{"EXPIRATION_INTERVAL", "250ms", 10 * time.Millisecond, time.Minute, &c.Interval},
	} {
		d, err := time.ParseDuration(envOrDefault(p.key, p.fallback))
		if err != nil || d < p.min || d > p.max || d%time.Microsecond != 0 {
			return c, fmt.Errorf("%s doit être une durée entre %s et %s (précision microseconde)", p.key, p.min, p.max)
		}
		*p.dest = d
	}
	return c, nil
}
