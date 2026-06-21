package config

import "testing"

func TestLoadRequiresStrongJWTSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("expected short JWT secret to be rejected")
	}
}

func TestLoadAcceptsValidConfiguration(t *testing.T) {
	t.Setenv("JWT_SECRET", "local-dev-secret")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr == "" || cfg.JWTTTL <= 0 {
		t.Fatalf("invalid defaults: %+v", cfg)
	}
}

func TestLoadRejectsInvalidDuration(t *testing.T) {
	t.Setenv("JWT_SECRET", "local-dev-secret")
	t.Setenv("JWT_TTL", "not-a-duration")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid JWT_TTL to be rejected")
	}
}
