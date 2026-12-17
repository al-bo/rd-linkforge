package rest

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/al-bo/rd-linkforge/internal/click"
)

func (s *Server) handleRedirect(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	resolved, err := s.links.Resolve(r.Context(), code)
	if err != nil {
		s.writeLinkError(w, r, err)
		return
	}

	s.clicks.Submit(click.Click{
		OwnerID:   resolved.OwnerID,
		Code:      code,
		At:        s.clock().UTC(),
		IPHash:    hashIP(s.hashKey, r.RemoteAddr),
		Referer:   r.Referer(),
		UserAgent: r.UserAgent(),
	})

	w.Header().Set("Cache-Control", "private, max-age=0")
	http.Redirect(w, r, resolved.Target, http.StatusFound)
}
