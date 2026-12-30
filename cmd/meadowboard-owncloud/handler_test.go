package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/app-owncloud/internal/manifest"
	"github.com/meadowboard/app-owncloud/locales"
)

func TestHandler_ServesTheManifestAndCatalogues(t *testing.T) {
	cat, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.New("https://owncloud-app.example.com", "1.0.0", cat.Locales())
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(m, cat)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]struct {
		status int
		body   string
	}{
		"/manifest.json":   {http.StatusOK, `"id": "com.meadowboard.owncloud"`},
		"/locales/en.json": {http.StatusOK, `"app.name": "ownCloud"`},
		"/locales/xx.json": {http.StatusNotFound, ""},
		"/healthz":         {http.StatusNoContent, ""},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want.status || !strings.Contains(w.Body.String(), want.body) {
			t.Errorf("GET %s = %d %s, want %d with %q", path, w.Code, w.Body, want.status, want.body)
		}
	}
}
