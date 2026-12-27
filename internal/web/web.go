// Package web serves the browser client, which is embedded in the binary.
//
// The client is written in TypeScript in the client directory. The bundle in
// static/app.js is generated from it by go generate, and is checked in so that
// building the server needs nothing but Go.
package web

//go:generate go run ./bundle

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
)

//go:embed static
var static embed.FS

// contentSecurityPolicy allows only same-origin resources. Pico CSS embeds its
// icons as data URLs.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// contentTypes has the types of the files that make up the client. Package mime
// is not reliable for them, because it takes settings of the system into account.
// Browsers do not run scripts that have the wrong type.
var contentTypes = map[string]string{
	"":      "text/html; charset=utf-8", // the root path
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
}

// Handler returns a handler that serves the client at the root path, and QR codes
// of join links at /qr.svg.
func Handler() http.Handler {
	root, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // unreachable: the path is a valid constant
	}
	mux := http.NewServeMux()
	files := http.FileServerFS(root)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if t, ok := contentTypes[path.Ext(r.URL.Path)]; ok {
			w.Header().Set("Content-Type", t) // replaced if there is an error
		}
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /qr.svg", serveQR)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// Embedded files have no modification time to revalidate against.
		h.Set("Cache-Control", "no-cache")
		mux.ServeHTTP(w, r)
	})
}
