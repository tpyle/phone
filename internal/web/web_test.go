package web_test

import (
	"bytes"
	"encoding/xml"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/tpyle/phone/internal/web"
	"github.com/tpyle/phone/internal/web/bundle/client"
)

func get(path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	web.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestHandler(t *testing.T) {
	tests := []struct {
		path, contentType, contains string
		status                      int
	}{
		{"/", "text/html", `name="viewport"`, http.StatusOK},
		{"/app.css", "text/css", "", http.StatusOK},
		{"/app.js", "text/javascript", "", http.StatusOK},
		{"/vendor/pico/pico.min.css", "text/css", "Pico CSS", http.StatusOK},
		{"/missing", "text/plain", "", http.StatusNotFound},
		{"/client/main.ts", "text/plain", "", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			w := get(tt.path)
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

// TestContentTypesIgnoreSystem matters on Windows, where other programs can
// change the types that package mime reports.
func TestContentTypesIgnoreSystem(t *testing.T) {
	for _, ext := range []string{".js", ".css", ".html"} {
		old := mime.TypeByExtension(ext)
		if err := mime.AddExtensionType(ext, "text/plain"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mime.AddExtensionType(ext, old) })
	}
	for path, want := range map[string]string{
		"/":        "text/html; charset=utf-8",
		"/app.js":  "text/javascript; charset=utf-8",
		"/app.css": "text/css; charset=utf-8",
	} {
		if got := get(path).Header().Get("Content-Type"); got != want {
			t.Errorf("%s: content type = %q, want %q", path, got, want)
		}
	}
}

func TestQR(t *testing.T) {
	// httptest requests are for example.com.
	tests := []struct {
		url    string
		status int
	}{
		{"http://example.com/#BCDFG", http.StatusOK},
		{"https://example.com/#BCDFG", http.StatusOK},
		{"https://evil.example/#BCDFG", http.StatusBadRequest},
		{"https://example.com@evil.example/", http.StatusBadRequest},
		{"javascript://example.com/", http.StatusBadRequest},
		{"BCDFG", http.StatusBadRequest},
		{"", http.StatusBadRequest},
		{"http://example.com/#" + strings.Repeat("x", 5000), http.StatusBadRequest},
	}
	for _, tt := range tests {
		w := get("/qr.svg?url=" + url.QueryEscape(tt.url))
		if w.Code != tt.status {
			t.Errorf("%.40q: status = %d, want %d", tt.url, w.Code, tt.status)
			continue
		}
		if tt.status == http.StatusOK {
			if got := w.Header().Get("Content-Type"); got != "image/svg+xml" {
				t.Errorf("content type = %q", got)
			}
			if err := xml.Unmarshal(w.Body.Bytes(), new(struct{})); err != nil {
				t.Errorf("not valid XML: %v", err)
			}
		}
	}
}

// TestBundleIsCurrent fails if the client changed without running go generate.
func TestBundleIsCurrent(t *testing.T) {
	want, err := client.Build("client/main.ts")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("static/app.js is out of date: run make generate")
	}
}

func TestBuildReportsErrors(t *testing.T) {
	if _, err := client.Build("client/missing.ts"); err == nil {
		t.Error("no error for a missing file")
	}
}
