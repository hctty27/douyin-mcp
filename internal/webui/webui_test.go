package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRenderEscapesPrivateView(t *testing.T) {
	if !Available() {
		t.Skip("frontend assets not built")
	}
	w := httptest.NewRecorder()
	w.Header().Set("Cache-Control", "no-store")
	if !Render(w, 401, "login", "", map[string]string{"Error": "</div><script>alert(1)</script>"}) {
		t.Fatal("render failed")
	}
	if w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "<script>alert(1)</script>") {
		t.Fatal("unsafe auth response")
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatal("missing same-origin script restriction")
	}
}
