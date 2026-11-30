package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// get sends one GET request through the same static routes main() uses.
func get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerStatic(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestStaticFilesServedWithCorrectType(t *testing.T) {
	// With nosniff on, the browser trusts Content-Type only, so it must be right.
	cases := map[string]string{
		"/":                   "text/html",
		"/game.js":            "javascript",
		"/three.min.js":       "javascript",
		"/manifest.json":      "application/json",
		"/sw.js":              "javascript",
		"/icons/icon-192.png": "image/png",
		"/icons/icon-512.png": "image/png",
	}
	for path, wantType := range cases {
		w := get(t, path)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", path, w.Code)
			continue
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, wantType) {
			t.Errorf("%s: Content-Type %q, want it to contain %q", path, ct, wantType)
		}
	}
}

func TestIconsFolderDoesNotListFiles(t *testing.T) {
	w := get(t, "/icons/")
	if strings.Contains(w.Body.String(), "icon-") {
		t.Errorf("/icons/ lists the folder contents: %q", w.Body.String())
	}
}

func TestOtherPublicFilesNotServed(t *testing.T) {
	// three.LICENSE sits in ./public but was never listed, so it must stay hidden.
	if w := get(t, "/three.LICENSE"); w.Code != http.StatusNotFound {
		t.Errorf("/three.LICENSE: status %d, want 404", w.Code)
	}
}
