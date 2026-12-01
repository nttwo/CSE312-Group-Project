package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRegisterRejectsBotNames(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newAuthRouter(nil, nil, nil, nil, nil)

	for _, name := range []string{"Waffle", "waffle", "NOODLE", "pickle", "Gizmo", "bean", "Toast", "kazoo", "SpOrK"} {
		body, err := json.Marshal(credentials{Username: name, Password: "Password1"})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/register", bytes.NewReader(body))
		req.Host = "localhost:8080"
		req.Header.Set("Origin", "http://localhost:8080")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 Conflict for bot name %q, got %d (%s)", name, rec.Code, rec.Body.String())
		}
	}

	if isReservedUsername("alice") {
		t.Fatal("normal username alice should not be reserved")
	}
}
