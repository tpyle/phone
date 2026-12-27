package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"rsc.io/qr"
)

// serveQR replies with an SVG image of a QR code for the URL given in the "url"
// query parameter. Only URLs on this server are accepted, so that it cannot be
// used to make codes for other sites.
func serveQR(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("url")
	u, err := url.Parse(target)
	if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
		http.Error(w, "url must be on this server", http.StatusBadRequest)
		return
	}
	code, err := qr.Encode(target, qr.M)
	if err != nil {
		http.Error(w, "url is too long", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = fmt.Fprint(w, svg(code))
}

// svg draws a QR code in black on white with the margin that scanners need.
func svg(code *qr.Code) string {
	const margin = 4
	var path strings.Builder
	for y := range code.Size {
		for x := range code.Size {
			if code.Black(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x+margin, y+margin)
			}
		}
	}
	size := code.Size + 2*margin
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`+
		`<path fill="#fff" d="M0 0h%dv%dH0z"/><path d="%s"/></svg>`, size, size, size, size, path.String())
}
