package rest

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/al-bo/rd-linkforge/internal/base62"
	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/al-bo/rd-linkforge/internal/transport"
)

type createLinkRequest struct {
	Target    string    `json:"target"`
	Alias     string    `json:"alias"`
	ExpiresAt time.Time `json:"expires_at"`
}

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

func (s *Server) handleCreateLink(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromContext(r.Context())

	var req createLinkRequest
	if !readJSON(w, r, &req) {
		return
	}

	created, err := s.links.Shorten(r.Context(), link.ShortenRequest{
		Target:    req.Target,
		Alias:     req.Alias,
		OwnerID:   userID,
		ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		s.writeLinkError(w, r, err)
		return
	}

	w.Header().Set("Location", r.URL.Path+"/"+created.Code)
	writeJSON(w, http.StatusCreated, newLinkResponse(created))
}

func (s *Server) handleListLinks(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromContext(r.Context())

	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_failed", "invalid query parameters")
		return
	}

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

	links, err := s.links.List(r.Context(), userID, page)
	if err != nil {
		s.writeLinkError(w, r, err)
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

func (s *Server) resolveOwnedLink(r *http.Request) (link.Link, error) {
	code := chi.URLParam(r, "code")
	resolved, err := s.links.Resolve(r.Context(), code)
	if err != nil {
		return link.Link{}, err
	}
	if resolved.OwnerID != userIDFromContext(r.Context()) {
		return link.Link{}, link.ErrForbidden
	}
	return resolved, nil
}

func (s *Server) handleGetLink(w http.ResponseWriter, r *http.Request) {
	resolved, err := s.resolveOwnedLink(r)
	if err != nil {
		s.writeLinkError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, newLinkResponse(resolved))
}

func (s *Server) handleDeleteLink(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromContext(r.Context())
	code := chi.URLParam(r, "code")

	if err := s.links.Delete(r.Context(), userID, code); err != nil {
		s.writeLinkError(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writeLinkError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, link.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "link not found")
	case errors.Is(err, link.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "access to this link is forbidden")
	case errors.Is(err, link.ErrExpired):
		writeError(w, http.StatusGone, "expired", "link has expired")
	case errors.Is(err, link.ErrAliasTaken):
		writeError(w, http.StatusConflict, "alias_taken", "alias is already taken")
	case errors.Is(err, link.ErrEmptyTarget), errors.Is(err, link.ErrInvalidTarget), errors.Is(err, link.ErrUnsupportedScheme):
		writeError(w, http.StatusBadRequest, "validation_failed", "target must be a valid HTTP or HTTPS URL")
	case errors.Is(err, link.ErrInvalidAlias), errors.Is(err, link.ErrReservedAlias):
		writeError(w, http.StatusBadRequest, "validation_failed", "invalid or reserved alias")
	case errors.Is(err, link.ErrInvalidExpiry):
		writeError(w, http.StatusBadRequest, "validation_failed", "expires_at must be in the future")
	case errors.Is(err, link.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, "validation_failed", "invalid cursor")
	case errors.Is(err, link.ErrEmptyOwner):
		writeError(w, http.StatusBadRequest, "validation_failed", "owner is required")
	default:
		s.logger.ErrorContext(r.Context(), "link request failed", transport.ErrorAttr(err))
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
