package upload

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestChunkedVideoUpload(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	manager, err := New(db, dir, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}

	ticket, link, err := manager.Create("video")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(link, "https://example.com/upload/")

	body, _ := json.Marshal(map[string]any{"name": "clip.mp4", "size": 12})
	initReq := httptest.NewRequest(http.MethodPost, "/upload/"+token+"/init", bytes.NewReader(body))
	initReq.Header.Set("Content-Type", "application/json")
	initRec := httptest.NewRecorder()
	manager.Handler().ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("init status %d: %s", initRec.Code, initRec.Body.String())
	}

	media := []byte{0, 0, 0, 12, 'f', 't', 'y', 'p', 0, 0, 0, 0}
	chunkReq := httptest.NewRequest(http.MethodPut, "/upload/"+token+"/chunk", bytes.NewReader(media))
	chunkReq.Header.Set("Upload-Offset", "0")
	chunkRec := httptest.NewRecorder()
	manager.Handler().ServeHTTP(chunkRec, chunkReq)
	if chunkRec.Code != http.StatusOK {
		t.Fatalf("chunk status %d: %s", chunkRec.Code, chunkRec.Body.String())
	}

	var response map[string]any
	if err := json.Unmarshal(chunkRec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["complete"] != true {
		t.Fatalf("upload did not complete: %#v", response)
	}

	updated, err := manager.Get(ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "uploaded" || updated.Size != int64(len(media)) {
		t.Fatalf("unexpected ticket: %#v", updated)
	}
	if _, err := os.Stat(updated.Path); err != nil {
		t.Fatalf("final file missing: %v", err)
	}
	sum := sha256.Sum256(media)
	if updated.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("unexpected SHA256: %s", updated.SHA256)
	}
}

func TestChunkOffsetMustMatch(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager, err := New(db, t.TempDir(), "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	_, link, err := manager.Create("video")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(link, "https://example.com/upload/")
	body, _ := json.Marshal(map[string]any{"name": "clip.mp4", "size": 12})
	initReq := httptest.NewRequest(http.MethodPost, "/upload/"+token+"/init", bytes.NewReader(body))
	initReq.Header.Set("Content-Type", "application/json")
	initRec := httptest.NewRecorder()
	manager.Handler().ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("init status %d", initRec.Code)
	}

	chunkReq := httptest.NewRequest(http.MethodPut, "/upload/"+token+"/chunk", bytes.NewReader([]byte{0, 0, 0, 12, 'f', 't', 'y', 'p', 0, 0, 0, 0}))
	chunkReq.Header.Set("Upload-Offset", "8")
	chunkRec := httptest.NewRecorder()
	manager.Handler().ServeHTTP(chunkRec, chunkReq)
	if chunkRec.Code != http.StatusConflict {
		t.Fatalf("expected offset conflict, got %d", chunkRec.Code)
	}
}

func TestUploadQuotaAndSingleClaim(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := New(db, t.TempDir(), "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := m.Create("video")
	if err != nil {
		t.Fatal(err)
	}
	first.ExpectedSize = maxReservedBytes
	first.Status = "uploaded"
	first.Path = "/test/path"
	first.SHA256 = "hash"
	if err = save(db, first); err != nil {
		t.Fatal(err)
	}
	_, link, err := m.Create("video")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(link, "https://example.com/upload/")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/upload/"+token+"/init", strings.NewReader(`{"name":"new.mp4","size":12}`))
	m.Handler().ServeHTTP(rec, req)
	if rec.Code != 507 {
		t.Fatalf("quota not enforced: %d", rec.Code)
	}
	if err = m.Claim(first.ID, first.Path, first.SHA256); err != nil {
		t.Fatal(err)
	}
	if err = m.Claim(first.ID, first.Path, first.SHA256); err == nil {
		t.Fatal("duplicate submit claim accepted")
	}
}
