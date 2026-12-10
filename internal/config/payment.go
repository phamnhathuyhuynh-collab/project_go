package config

import (
	"fmt"
	"strconv"
)

type PaymentConfig struct {
	Workers        int
	QueueSize      int
	FailurePercent int
}

func LoadPayment() (PaymentConfig, error) {
	var c PaymentConfig
	for _, p := range []struct {
		key, fallback string
		min, max      int
		dest          *int
	}{
		{"PAYMENT_WORKERS", "4", 1, 64, &c.Workers},
		{"PAYMENT_QUEUE_SIZE", "32", 1, 1024, &c.QueueSize},
		{"PAYMENT_FAILURE_PERCENT", "10", 0, 100, &c.FailurePercent},
	} {
		n, err := strconv.Atoi(envOrDefault(p.key, p.fallback))
		if err != nil || n < p.min || n > p.max {
			return c, fmt.Errorf("%s doit être un entier entre %d et %d", p.key, p.min, p.max)
		}
		*p.dest = n
	}
	return c, nil
}
