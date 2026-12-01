package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// Every client file must tell the browser to check with the server before reusing a saved copy,
// so players get a new game.js right after a deploy. (get() is defined in static_test.go.)
func TestClientFilesSentWithNoCache(t *testing.T) {
	for _, path := range []string{"/", "/game.js", "/three.min.js", "/manifest.json", "/sw.js", "/icons/icon-192.png"} {
		w := get(t, path)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", path, w.Code)
			continue
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: Cache-Control %q, want \"no-cache\"", path, cc)
		}
	}
}

// Checking is cheap: an unchanged file comes back as 304 Not Modified with an empty body.
func TestUnchangedFileAnswers304(t *testing.T) {
	first := get(t, "/game.js")
	lastMod := first.Header().Get("Last-Modified")
	if lastMod == "" {
		t.Fatal("game.js has no Last-Modified header, so the browser can't ask whether it changed")
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerStatic(r)
	req := httptest.NewRequest(http.MethodGet, "/game.js", nil)
	req.Header.Set("If-Modified-Since", lastMod) // what the browser sends when it has a saved copy
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotModified {
		t.Fatalf("unchanged game.js: status %d, want 304", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("a 304 must have no body, got %d bytes", w.Body.Len())
	}
}
