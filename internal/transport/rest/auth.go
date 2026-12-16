package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/transport"
)

type credentialsRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type userResponse struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

type loginResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

func readCredentials(w http.ResponseWriter, r *http.Request) (auth.Credentials, bool) {
	var req credentialsRequest
	if !readJSON(w, r, &req) {
		return auth.Credentials{}, false
	}
	if req.Email == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "validation_failed", "email and password are required")
		return auth.Credentials{}, false
	}
	return auth.Credentials{Email: req.Email, Password: req.Password}, true
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	credentials, ok := readCredentials(w, r)
	if !ok {
		return
	}

	user, err := s.accounts.Register(r.Context(), credentials)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, userResponse{
		ID:        user.ID,
		Email:     user.Email,
		CreatedAt: user.CreatedAt.UTC(),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	credentials, ok := readCredentials(w, r)
	if !ok {
		return
	}

	token, err := s.accounts.Login(r.Context(), credentials)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, loginResponse{
		AccessToken: token.Value,
		ExpiresIn:   int64(token.ExpiresAt.Sub(s.clock()) / time.Second),
	})
}

func (s *Server) writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "validation_failed", "invalid email")
	case errors.Is(err, auth.ErrInvalidPassword):
		writeError(w, http.StatusBadRequest, "validation_failed", "invalid password")
	case errors.Is(err, auth.ErrEmailTaken):
		writeError(w, http.StatusConflict, "email_taken", "email is already taken")
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid email or password")
	default:
		s.logger.ErrorContext(r.Context(), "account request failed", transport.ErrorAttr(err))
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
