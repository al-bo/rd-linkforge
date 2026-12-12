package rest

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/al-bo/rd-linkforge/internal/base62"
	"github.com/al-bo/rd-linkforge/internal/link"
)

type linkResponse struct {
	Code      string    `json:"code"`
	Target    string    `json:"target"`
	OwnerID   string    `json:"owner_id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
}

func newLinkResponse(l link.Link) linkResponse {
	return linkResponse{
		Code:      l.Code,
		Target:    l.Target,
		OwnerID:   l.OwnerID,
		CreatedAt: l.CreatedAt.UTC(),
		ExpiresAt: l.ExpiresAt.UTC(),
	}
}

type linkPageResponse struct {
	Items      []linkResponse `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

func (s *Server) handleListLinks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, ok := ctx.Value(userIDKey{}).(string)
	if !ok || userID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid token")
		return
	}

	q := r.URL.Query()
	page := link.Page{Cursor: q.Get("cursor")}
	if q.Has("limit") {
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_failed", "limit must be an integer")
			return
		}
		page.Limit = limit
	}
	page = page.Normalize()

	links, err := s.links.List(ctx, userID, page)
	if errors.Is(err, link.ErrInvalidCursor) {
		writeError(w, http.StatusBadRequest, "validation_failed", "invalid cursor")
		return
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "list links", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}

	resp := linkPageResponse{Items: make([]linkResponse, len(links))}
	for i, l := range links {
		resp.Items[i] = newLinkResponse(l)
	}
	if len(links) == page.Limit {
		resp.NextCursor = base62.Encode(links[len(links)-1].ID)
	}

	writeJSON(w, http.StatusOK, resp)
}
