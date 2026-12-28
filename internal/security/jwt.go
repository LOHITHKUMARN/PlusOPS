package security

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	jwtIssuer   = "pulseops"
	jwtAudience = "pulseops-api"
)

// TokenClaims represents the JWT payload for PulseOps access and refresh tokens.
type TokenClaims struct {
	UserID       string `json:"uid"`
	Email        string `json:"email,omitempty"`
	FullName     string `json:"name,omitempty"`
	IsSuperAdmin bool   `json:"sa,omitempty"`
	TokenType    string `json:"typ"`
	jwt.RegisteredClaims
}

// JWTManager issues and validates signed JWT access and refresh tokens.
type JWTManager struct {
	accessSecret  []byte
	refreshSecret []byte
	accessTTL     time.Duration
	refreshTTL    time.Duration
}

// NewJWTManager constructs a JWTManager with separate secrets and TTLs for access and refresh tokens.
func NewJWTManager(accessSecret, refreshSecret string, accessTTL, refreshTTL time.Duration) *JWTManager {
	return &JWTManager{
		accessSecret:  []byte(accessSecret),
		refreshSecret: []byte(refreshSecret),
		accessTTL:     accessTTL,
		refreshTTL:    refreshTTL,
	}
}

// GenerateAccessToken creates a signed short-lived JWT access token.
func (m *JWTManager) GenerateAccessToken(userID, email, fullName string, isSuperAdmin bool) (string, time.Time, error) {
	now := time.Now().UTC()
	exp := now.Add(m.accessTTL)

	claims := TokenClaims{
		UserID:       userID,
		Email:        email,
		FullName:     fullName,
		IsSuperAdmin: isSuperAdmin,
		TokenType:    "access",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Subject:   userID,
			Issuer:    jwtIssuer,
			Audience:  jwt.ClaimStrings{jwtAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.accessSecret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access token: %w", err)
	}
	return signed, exp, nil
}

// GenerateRefreshToken creates a signed long-lived JWT refresh token tied to a session ID.
func (m *JWTManager) GenerateRefreshToken(userID, sessionID string) (string, time.Time, error) {
	now := time.Now().UTC()
	exp := now.Add(m.refreshTTL)

	claims := TokenClaims{
		UserID:    userID,
		TokenType: "refresh",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        sessionID,
			Subject:   userID,
			Issuer:    jwtIssuer,
			Audience:  jwt.ClaimStrings{jwtAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.refreshSecret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign refresh token: %w", err)
	}
	return signed, exp, nil
}

// ParseAccessToken validates an access token and returns its claims.
func (m *JWTManager) ParseAccessToken(tokenStr string) (*TokenClaims, error) {
	return m.parse(tokenStr, m.accessSecret, "access")
}

// ParseRefreshToken validates a refresh token and returns its claims.
func (m *JWTManager) ParseRefreshToken(tokenStr string) (*TokenClaims, error) {
	return m.parse(tokenStr, m.refreshSecret, "refresh")
}

func (m *JWTManager) parse(tokenStr string, secret []byte, expectedType string) (*TokenClaims, error) {
	token, err := jwt.ParseWithClaims(
		tokenStr,
		&TokenClaims{},
		func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(jwtIssuer),
		jwt.WithAudience(jwtAudience),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(*TokenClaims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid token")
	}
	if claims.TokenType != expectedType {
		return nil, fmt.Errorf("unexpected token type: %s", claims.TokenType)
	}
	if claims.ID == "" || claims.Subject == "" || claims.UserID == "" {
		return nil, errors.New("missing required token identifiers")
	}
	return claims, nil
}
