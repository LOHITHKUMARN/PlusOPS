package config

import "testing"

func TestConfigValidation(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("JWT_ACCESS_SECRET", defaultDevAccessSecret)
	t.Setenv("JWT_REFRESH_SECRET", defaultDevRefreshSecret)
	if _, err := Load(); err == nil {
		t.Fatalf("expected production to reject default dev secrets")
	}

	t.Setenv("APP_ENV", "production")
	t.Setenv("JWT_ACCESS_SECRET", "prod_access_secret_key_that_is_over_32_chars_long")
	t.Setenv("JWT_REFRESH_SECRET", "prod_access_secret_key_that_is_over_32_chars_long")
	if _, err := Load(); err == nil {
		t.Fatalf("expected identical access and refresh secrets to be rejected")
	}

	t.Setenv("JWT_REFRESH_SECRET", "prod_refresh_secret_key_that_is_over_32_chars_long")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected valid production config to load, got: %v", err)
	}
	if !cfg.CookieSecure {
		t.Fatalf("expected CookieSecure=true in production")
	}
}
