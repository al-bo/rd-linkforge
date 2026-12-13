package rest

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/al-bo/rd-linkforge/internal/link"
)

func TestListLinksRejectsMalformedQuery(t *testing.T) {
	e := newEnv(t)
	for _, query := range []string{"limit=%ZZ", "cursor=%ZZ", "limit=1;2", "limit=1&cursor=%ZZ"} {
		t.Run(query, func(t *testing.T) {
			e.do("GET", "/api/v1/links?"+query, "u1", "").wantError(t, 400, "validation_failed")
		})
	}
}

func TestEmptyOwnerIsAValidationError(t *testing.T) {
	s := NewServer("", nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/links", nil)
	s.writeLinkError(w, r, fmt.Errorf("list: %w", link.ErrEmptyOwner))
	reply{w.Code, w.Header(), w.Body.String()}.wantError(t, 400, "validation_failed")
}

type failingWriter struct{ http.ResponseWriter }

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestOpenAPIWriteFailureIsLogged(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	s := NewServer("", nil, WithLogger(logger))
	w := failingWriter{httptest.NewRecorder()}
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	if !strings.Contains(logs.String(), io.ErrClosedPipe.Error()) {
		t.Fatalf("missing write error in log: %s", logs.String())
	}
}
