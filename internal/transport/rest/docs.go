package rest

import (
	"compress/gzip"
	"embed"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/al-bo/rd-linkforge/internal/transport"
)

//go:embed openapi.yaml ui
//go:embed docs/index.html docs/init.js docs/swagger-ui/*.gz
//go:embed docs/swagger-ui/LICENSE docs/swagger-ui/NOTICE docs/swagger-ui/swagger-ui-bundle.js.LICENSE
var webFS embed.FS

func (s *Server) registerDocs(router chi.Router) {
	router.Get(routeOpenAPI, s.handleOpenAPI)

	// Keep /docs available as a short code. Only /docs/ serves the UI.
	router.Get(routeDocs, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.ServeFileFS(w, r, webFS, "docs/index.html")
	})
	router.Get(routeDocs+"init.js", webFile("docs/init.js"))
	router.Get(routeDocs+"LICENSE", webFile("docs/swagger-ui/LICENSE"))
	router.Get(routeDocs+"NOTICE", webFile("docs/swagger-ui/NOTICE"))
	router.Get(routeDocs+"swagger-ui-bundle.js.LICENSE.txt", webFile("docs/swagger-ui/swagger-ui-bundle.js.LICENSE"))
	router.Get(routeDocs+"swagger-ui.css", s.swaggerAsset("swagger-ui.css", "text/css"))
	router.Get(routeDocs+"swagger-ui-bundle.js", s.swaggerAsset("swagger-ui-bundle.js", "text/javascript"))
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	spec, err := webFS.Open("openapi.yaml")
	if err != nil {
		s.logger.ErrorContext(r.Context(), "open OpenAPI document", transport.ErrorAttr(err))
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	defer spec.Close()

	w.Header().Set("Content-Type", "application/yaml")
	if _, err := io.Copy(w, spec); err != nil {
		s.logger.ErrorContext(r.Context(), "write OpenAPI document", transport.ErrorAttr(err))
	}
}

func webFile(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, webFS, path)
	}
}

// Keep one compressed copy in the binary and stream it directly to browsers.
func (s *Server) swaggerAsset(name, contentType string) http.HandlerFunc {
	path := "docs/swagger-ui/" + name + ".gz"
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType+"; charset=utf-8")
		w.Header().Set("Vary", "Accept-Encoding")
		for encoding := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
			if strings.EqualFold(strings.TrimSpace(encoding), "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				http.ServeFileFS(w, r, webFS, path)
				return
			}
		}

		file, err := webFS.Open(path)
		if err != nil {
			s.logger.ErrorContext(r.Context(), "open Swagger UI asset", transport.ErrorAttr(err))
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		defer file.Close()
		reader, err := gzip.NewReader(file)
		if err != nil {
			s.logger.ErrorContext(r.Context(), "decompress Swagger UI asset", transport.ErrorAttr(err))
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		defer reader.Close()
		if _, err := io.Copy(w, reader); err != nil {
			s.logger.ErrorContext(r.Context(), "write Swagger UI asset", transport.ErrorAttr(err))
		}
	}
}
