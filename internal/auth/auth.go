package auth

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const defaultBcryptCost = 12

// The salt and digest stay fixed; the cost matches real password checks.
const dummyHashFormat = "$2a$%02d$XajjQvNhvvRt5GSeFk1xFeyqRrsxkhBkUiQeg0dt.wU1qD4aFDcga"

// Service registers users and authenticates credentials. It is safe for
// concurrent use if its UserStore and Issuer are safe for concurrent use.
type Service struct {
	users      UserStore
	issuer     Issuer
	bcryptCost int
	dummyHash  string
}

type serviceOptions struct {
	bcryptCost int
}

// ServiceOption configures a Service during construction. Options returned by
// this package can be reused across concurrent calls to NewService.
type ServiceOption func(*serviceOptions)

func NewService(users UserStore, issuer Issuer, opts ...ServiceOption) *Service {
	cfg := serviceOptions{bcryptCost: defaultBcryptCost}
	for _, opt := range opts {
		opt(&cfg)
	}

	return &Service{
		users:      users,
		issuer:     issuer,
		bcryptCost: cfg.bcryptCost,
		dummyHash:  fmt.Sprintf(dummyHashFormat, cfg.bcryptCost),
	}
}

func WithBcryptCost(cost int) ServiceOption {
	return func(cfg *serviceOptions) {
		if cost >= bcrypt.MinCost && cost <= bcrypt.MaxCost {
			cfg.bcryptCost = cost
		}
	}
}

func (s *Service) Register(ctx context.Context, c Credentials) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}

	email := strings.TrimSpace(c.Email)
	if len(email) > 254 {
		return User{}, ErrInvalidEmail
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return User{}, ErrInvalidEmail
	}
	if len(c.Password) < 8 || len(c.Password) > 72 {
		return User{}, ErrInvalidPassword
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), s.bcryptCost)
	if err != nil {
		return User{}, fmt.Errorf("auth: hash password: %w", err)
	}
	user, err := s.users.Create(ctx, User{Email: email, PasswordHash: string(hash)})
	if err != nil {
		return User{}, fmt.Errorf("auth: create user: %w", err)
	}
	user.PasswordHash = ""

	return user, nil
}

func (s *Service) Login(ctx context.Context, c Credentials) (Token, error) {
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}

	user, err := s.users.ByEmail(ctx, strings.TrimSpace(c.Email))
	missing := errors.Is(err, ErrUserNotFound)
	if err != nil && !missing {
		return Token{}, fmt.Errorf("auth: find user: %w", err)
	}

	hash := user.PasswordHash
	if missing {
		hash = s.dummyHash
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(c.Password)); err != nil || missing || len(c.Password) > 72 {
		return Token{}, ErrInvalidCredentials
	}

	user.PasswordHash = ""
	token, err := s.issuer.Issue(ctx, user)
	if err != nil {
		return Token{}, fmt.Errorf("auth: issue access token: %w", err)
	}

	return token, nil
}
