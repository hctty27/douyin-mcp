package mcpserver

import (
	"github.com/hctty27/douyin-mcp/internal/webui"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReactPortalAssets(t *testing.T) {
	app, _ := newAvatarTest(t)
	authServer, _, _ := issueAuditTestToken(t, app)
	mux := http.NewServeMux()
	app.RegisterPortal(mux, authServer)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	built := webui.Available()
	for _, path := range []string{"/", "/docs"} {
		w := get(path)
		if w.Code != 200 {
			t.Fatalf("public page %s: %d", path, w.Code)
		}
		if built {
			if !strings.Contains(w.Body.String(), "/portal-assets/app.js") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
				t.Fatalf("React shell not served: %s", path)
			}
		} else if strings.Contains(w.Body.String(), "/portal-assets/app.js") {
			t.Fatal("missing build must use legacy shell")
		}
	}
	for _, asset := range []string{"app.js", "app.css"} {
		w := get("/portal-assets/" + asset)
		if built && (w.Code != 200 || w.Body.Len() == 0 || w.Header().Get("X-Content-Type-Options") != "nosniff") {
			t.Fatalf("invalid asset: %s %d", asset, w.Code)
		}
		if !built && w.Code != 404 {
			t.Fatalf("missing asset should return 404: %s", asset)
		}
	}
	if w := get("/portal-assets/README.txt"); w.Code != 404 {
		t.Fatal("non-public asset exposed")
	}
	if w := get("/admin"); strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe-inline") {
		t.Fatal("admin CSP allows inline scripts")
	}
}
