package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phone/internal/web"
)

func TestHandler(t *testing.T) {
	tests := []struct {
		path, contentType, contains string
		status                      int
	}{
		{"/", "text/html", `name="viewport"`, http.StatusOK},
		{"/app.css", "text/css", "", http.StatusOK},
		{"/vendor/pico/pico.min.css", "text/css", "Pico CSS", http.StatusOK},
		{"/missing", "text/plain", "", http.StatusNotFound},
		{"/../web.go", "", "", http.StatusNotFound},
	}
	h := web.Handler()
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
			if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, tt.contentType) {
				t.Errorf("content type = %q", got)
			}
			if !strings.Contains(w.Body.String(), tt.contains) {
				t.Errorf("body does not contain %q", tt.contains)
			}
			if w.Header().Get("Content-Security-Policy") == "" {
				t.Error("no content security policy")
			}
		})
	}
}
