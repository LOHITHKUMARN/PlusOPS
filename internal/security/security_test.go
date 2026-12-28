package security

import (
	"context"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestPasswordHashAndVerify(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatalf("expected short password to fail")
	}

	hash, err := HashPassword("Sup3rS3cret!")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}

	ok, err := VerifyPassword("Sup3rS3cret!", hash)
	if err != nil || !ok {
		t.Fatalf("expected password verification to succeed, ok=%v err=%v", ok, err)
	}

	ok, err = VerifyPassword("WrongPassword", hash)
	if err != nil || ok {
		t.Fatalf("expected wrong password to fail verification")
	}

	if _, err := VerifyPassword("pw", "invalid-format"); err == nil {
		t.Fatalf("expected invalid hash format to return error")
	}

	// Ensure DummyVerify executes without panic.
	DummyVerify()
}

func TestTokenHelpers(t *testing.T) {
	h1 := HashToken("abc")
	h2 := HashToken("abc")
	h3 := HashToken("def")
	if h1 != h2 || h1 == h3 || len(h1) != 64 {
		t.Fatalf("unexpected HashToken output")
	}

	tok, err := GenerateRandomToken(24)
	if err != nil || len(tok) == 0 {
		t.Fatalf("GenerateRandomToken failed: %v", err)
	}
}

func TestJWTManagerValidation(t *testing.T) {
	mgr := NewJWTManager(
		"access_secret_at_least_32_characters_long",
		"refresh_secret_at_least_32_characters_long",
		15*time.Minute,
		24*time.Hour,
	)

	access, _, err := mgr.GenerateAccessToken("user-1", "sre@pulseops.io", "Alex SRE", true)
	if err != nil {
		t.Fatalf("GenerateAccessToken failed: %v", err)
	}

	claims, err := mgr.ParseAccessToken(access)
	if err != nil {
		t.Fatalf("ParseAccessToken failed: %v", err)
	}
	if claims.UserID != "user-1" || !claims.IsSuperAdmin || claims.ID == "" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	if _, err := mgr.ParseRefreshToken(access); err == nil {
		t.Fatalf("expected access token to be rejected as refresh token")
	}

	refresh, _, err := mgr.GenerateRefreshToken("user-1", "sess-1")
	if err != nil {
		t.Fatalf("GenerateRefreshToken failed: %v", err)
	}
	if _, err := mgr.ParseAccessToken(refresh); err == nil {
		t.Fatalf("expected refresh token to be rejected as access token")
	}

	if _, err := mgr.ParseAccessToken("not.a.jwt"); err == nil {
		t.Fatalf("expected malformed token to fail")
	}

	// Expired token
	expiredMgr := NewJWTManager(
		"access_secret_at_least_32_characters_long",
		"refresh_secret_at_least_32_characters_long",
		-1*time.Minute,
		-1*time.Minute,
	)
	expiredTok, _, _ := expiredMgr.GenerateAccessToken("user-1", "sre@pulseops.io", "Alex", false)
	if _, err := mgr.ParseAccessToken(expiredTok); err == nil {
		t.Fatalf("expected expired token to fail")
	}

	// Wrong issuer
	wrongIss := jwt.NewWithClaims(jwt.SigningMethodHS256, TokenClaims{
		UserID:    "user-1",
		TokenType: "access",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-1",
			Subject:   "user-1",
			Issuer:    "evil",
			Audience:  jwt.ClaimStrings{jwtAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	wrongIssStr, _ := wrongIss.SignedString([]byte("access_secret_at_least_32_characters_long"))
	if _, err := mgr.ParseAccessToken(wrongIssStr); err == nil {
		t.Fatalf("expected wrong issuer token to fail")
	}
}

func TestRateLimiterNilFallback(t *testing.T) {
	rl := NewRateLimiter(nil)
	allowed, _, _, err := rl.Allow(context.Background(), "k", 5, time.Minute)
	if err != nil || !allowed {
		t.Fatalf("expected nil-client rate limiter to allow gracefully")
	}
}
