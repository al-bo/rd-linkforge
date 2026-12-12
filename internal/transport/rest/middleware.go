package rest

import (
	"context"
	"net/http"
	"strings"
)

type userIDKey struct{}

func userIDFromContext(ctx context.Context) string {
	return ctx.Value(userIDKey{}).(string)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		fields := strings.Fields(header)

		if len(fields) != 2 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "wrong Authorization header")
			return
		}

		scheme, token := fields[0], fields[1]

		if !strings.EqualFold(scheme, "Bearer") {
			writeError(w, http.StatusUnauthorized, "unauthorized", "wrong Authorization header")
			return
		}

		if s.verifier == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "wrong Authorization header")
			return
		}

		claims, err := s.verifier.Verify(r.Context(), token)

		if err != nil || claims.UserID == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid token")
			return
		}

		ctx := context.WithValue(r.Context(), userIDKey{}, claims.UserID)

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
