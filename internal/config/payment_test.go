package config

import "testing"

func TestLoadPayment(t *testing.T) {
	for _, tc := range []struct {
		name, workers, queue, failure string
		wantErr                       bool
	}{
		{"defaults", "", "", "", false}, {"valid", "8", "128", "0", false}, {"workers zero", "0", "32", "10", true}, {"queue invalid", "4", "x", "10", true}, {"failure too high", "4", "32", "101", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PAYMENT_WORKERS", tc.workers)
			t.Setenv("PAYMENT_QUEUE_SIZE", tc.queue)
			t.Setenv("PAYMENT_FAILURE_PERCENT", tc.failure)
			c, err := LoadPayment()
			if (err != nil) != tc.wantErr {
				t.Fatalf("config=%+v err=%v", c, err)
			}
			if tc.name == "defaults" && c != (PaymentConfig{4, 32, 10}) {
				t.Fatal(c)
			}
		})
	}
}
