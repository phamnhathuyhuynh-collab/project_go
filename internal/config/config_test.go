package config

import "testing"

func TestValidateJWT(t *testing.T) {
	tests := []struct {
		name    string
		config  Config
		wantErr bool
	}{
		{name: "valid", config: Config{JWTSecret: "0123456789abcdef0123456789abcdef", JWTExpiration: "24h"}},
		{name: "missing secret", config: Config{JWTExpiration: "24h"}, wantErr: true},
		{name: "weak secret", config: Config{JWTSecret: "short", JWTExpiration: "24h"}, wantErr: true},
		{name: "invalid expiration", config: Config{JWTSecret: "0123456789abcdef0123456789abcdef", JWTExpiration: "later"}, wantErr: true},
		{name: "nonpositive expiration", config: Config{JWTSecret: "0123456789abcdef0123456789abcdef", JWTExpiration: "0s"}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.config.ValidateJWT()
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateJWT() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestLoadDoesNotInventJWTSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	t.Setenv("JWT_EXPIRATION", "")
	config := Load()
	if config.JWTSecret != "" {
		t.Fatalf("JWT_SECRET doit rester vide si absent, valeur reçue %q", config.JWTSecret)
	}
	if config.JWTExpiration != "24h" {
		t.Fatalf("JWT_EXPIRATION par défaut = %q, attendu 24h", config.JWTExpiration)
	}
}
