package upload

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"github.com/hctty27/douyin-mcp/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAvatarUploadKindsAndZIPTraversal(t *testing.T) {
	db, e := store.Open(t.TempDir() + "/state.db")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	m, e := New(db, t.TempDir(), "https://example.com")
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		kind, name string
		data       []byte
		want       int
	}{
		{"audio", "sample.wav", []byte("RIFF0000WAVE"), 200},
		{"audio", "fake.mp3", []byte("not audio"), 415},
		{"zip", "code.zip", testZIP(t, "src/main.js"), 200},
		{"zip", "unsafe.zip", testZIP(t, "../escape.js"), 415},
	} {
		_, link, e := m.Create(tc.kind)
		if e != nil {
			t.Fatal(e)
		}
		p := strings.TrimPrefix(link, "https://example.com")
		raw, _ := json.Marshal(map[string]any{"name": tc.name, "size": len(tc.data)})
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, httptest.NewRequest("POST", p+"/init", bytes.NewReader(raw)))
		if w.Code != 200 {
			t.Fatalf("init %d %s", w.Code, w.Body.String())
		}
		r := httptest.NewRequest("PUT", p+"/chunk", bytes.NewReader(tc.data))
		r.Header.Set("Upload-Offset", "0")
		w = httptest.NewRecorder()
		m.Handler().ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s: %d want %d: %s", tc.name, w.Code, tc.want, w.Body.String())
		}
	}
}
func testZIP(t *testing.T, name string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, e := w.Create(name)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.Write([]byte("test")); e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
