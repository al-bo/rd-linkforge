package auth

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Tokens issues and verifies JWT access tokens. It is safe for concurrent use
// if the supplied clock is safe for concurrent use.
type Tokens struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

var _ Issuer = (*Tokens)(nil)
var _ Verifier = (*Tokens)(nil)

type tokenOptions struct {
	now func() time.Time
}

// TokenOption configures Tokens during construction. Options returned by this
// package can be reused across concurrent calls to NewTokens.
type TokenOption func(*tokenOptions)

func WithTokenClock(now func() time.Time) TokenOption {
	return func(cfg *tokenOptions) {
		if now != nil {
			cfg.now = now
		}
	}
}

func NewTokens(secret []byte, ttl time.Duration, opts ...TokenOption) (*Tokens, error) {
	if len(secret) < 32 {
		return nil, fmt.Errorf("%w: secret must contain at least 32 bytes", ErrInvalidTokenConfig)
	}
	if ttl <= 0 {
		return nil, fmt.Errorf("%w: ttl must be positive", ErrInvalidTokenConfig)
	}

	cfg := tokenOptions{now: time.Now}
	for _, opt := range opts {
		opt(&cfg)
	}

	return &Tokens{secret: bytes.Clone(secret), ttl: ttl, now: cfg.now}, nil
}

func (t *Tokens) Issue(ctx context.Context, user User) (Token, error) {
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}
	if user.ID == "" {
		return Token{}, fmt.Errorf("%w: user ID is empty", ErrInvalidToken)
	}

	now := t.now().UTC()
	claims := jwt.RegisteredClaims{
		Subject:   user.ID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(t.ttl)),
	}
	value, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(t.secret)
	if err != nil {
		return Token{}, fmt.Errorf("auth: sign access token: %w", err)
	}

	return Token{Value: value, ExpiresAt: claims.ExpiresAt.Time}, nil
}

func (t *Tokens) Verify(ctx context.Context, value string) (Claims, error) {
	if err := ctx.Err(); err != nil {
		return Claims{}, err
	}

	var claims jwt.RegisteredClaims
	_, err := jwt.ParseWithClaims(value, &claims, func(_ *jwt.Token) (any, error) {
		return t.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(), jwt.WithTimeFunc(t.now))
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	if claims.Subject == "" {
		return Claims{}, fmt.Errorf("%w: subject is empty", ErrInvalidToken)
	}

	return Claims{UserID: claims.Subject, ExpiresAt: claims.ExpiresAt.UTC()}, nil
}
