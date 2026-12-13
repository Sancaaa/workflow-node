package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// The compiled Svelte 5 SPA and shared assets are embedded into the binary,
// so any missing bundle asset or broken SPA fallback is caught here.
func TestStaticServesThePageAndItsFiles(t *testing.T) {
	handler, err := Static()
	if err != nil {
		t.Fatal(err)
	}

	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `<div id="app">`) {
		t.Fatalf("the page: code %d, body %q", page.Code, page.Body.String())
	}
	if cc := page.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("GET / Cache-Control = %q, want no-cache", cc)
	}

	// Client-side SPA route falls back to index.html.
	spa := httptest.NewRecorder()
	handler.ServeHTTP(spa, httptest.NewRequest(http.MethodGet, "/apps/42", nil))
	if spa.Code != http.StatusOK || !strings.Contains(spa.Body.String(), `<div id="app">`) {
		t.Fatalf("SPA fallback /apps/42: code %d", spa.Code)
	}

	// Missing file with extension returns 404 instead of index.html.
	miss := httptest.NewRecorder()
	handler.ServeHTTP(miss, httptest.NewRequest(http.MethodGet, "/assets/does-not-exist.js", nil))
	if miss.Code != http.StatusNotFound {
		t.Errorf("GET /assets/does-not-exist.js = %d, want 404", miss.Code)
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("a POST to the page: code %d, want 405", post.Code)
	}

	// Every compiled Vite JS/CSS asset referenced in index.html must be embedded and served.
	assetRe := regexp.MustCompile(`(?:src|href)=["']/?(assets/[^"']+)["']`)
	matches := assetRe.FindAllStringSubmatch(page.Body.String(), -1)
	if len(matches) < 2 {
		t.Fatalf("expected compiled Vite JS+CSS references in dist/index.html (run npm run build in web/frontend): %s", page.Body.String())
	}
	for _, m := range matches {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+m[1], nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("/%s: code %d, %d bytes", m[1], rec.Code, rec.Body.Len())
		}
	}

	// The logos and avatar the sidebar/login links to.
	for _, path := range []string{
		"/workflow-node-mark.svg",
		"/headnode-mark.svg",
		"/infra-node-sole.svg",
		"/orchestra-node-sole.svg",
		"/sadaharu.jpg",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: code %d, %d bytes", path, rec.Code, rec.Body.Len())
		}
	}
}
