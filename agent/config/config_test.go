package config

import "testing"

func TestValidateAPIURL(t *testing.T) {
	if err := validateAPIURL("https://pulseops.example.com:8080", false); err != nil {
		t.Fatalf("expected https to be valid: %v", err)
	}
	if err := validateAPIURL("http://localhost:8080", false); err != nil {
		t.Fatalf("expected localhost http to be valid: %v", err)
	}
	if err := validateAPIURL("http://10.0.0.5:8080", false); err == nil {
		t.Fatalf("expected non-local http without allowInsecure to be rejected")
	}
	if err := validateAPIURL("http://10.0.0.5:8080", true); err != nil {
		t.Fatalf("expected non-local http with allowInsecure to be allowed: %v", err)
	}
}
