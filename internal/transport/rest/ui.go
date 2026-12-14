package rest

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func registerUI(router chi.Router) {
	router.Get("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, routeApp, http.StatusFound)
	})
	// Keep /app available to the redirect handler, just like /docs.
	router.Get(routeApp, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFileFS(w, r, webFS, "ui/index.html")
	})
	for _, name := range []string{
		"app.css", "app.js", "analytics.js", "chain.webp", "mark.svg", "icons.svg",
		"vendor/alpine-csp.min.js", "vendor/manrope-latin.woff2",
		"vendor/Alpine-LICENSE", "vendor/Manrope-LICENSE",
	} {
		router.Get(routeApp+name, webFile("ui/"+name))
	}
}
