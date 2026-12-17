package rest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/al-bo/rd-linkforge/internal/auth"
)

type userIDKey struct{}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// Limit backend work on API calls and redirects. WebSockets and profiles
// have their own lifetimes and never run through this middleware.
func requestDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func userIDFromContext(ctx context.Context) string {
	return ctx.Value(userIDKey{}).(string)
}

// REST headers and the first WebSocket message use the same bearer rules.
// Never forward verifier errors to a client.
func (s *Server) verifyBearer(ctx context.Context, authorization string) (auth.Claims, error) {
	fields := strings.Fields(authorization)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || s.verifier == nil {
		return auth.Claims{}, errors.New("wrong Authorization header")
	}
	claims, err := s.verifier.Verify(ctx, fields[1])
	if err != nil || claims.UserID == "" {
		return auth.Claims{}, errors.New("invalid token")
	}
	return claims, nil
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "expected one Authorization header")
			return
		}
		claims, err := s.verifyBearer(r.Context(), values[0])
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
			return
		}

		ctx := context.WithValue(r.Context(), userIDKey{}, claims.UserID)

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
