package upload

import (
	"archive/zip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hctty27/douyin-mcp/internal/webui"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/hctty27/douyin-mcp/internal/store"
)

const (
	videoMaxBytes    = int64(1 << 30)
	imageMaxBytes    = int64(25 << 20)
	chunkMaxBytes    = int64(8 << 20)
	ticketLifetime   = 30 * time.Minute
	diskReserve      = uint64(2 << 30)
	maxReservedBytes = int64(2 << 30)
)

type Ticket struct {
	ID            string    `json:"id"`
	TokenHash     string    `json:"token_hash"`
	Kind          string    `json:"kind"`
	Status        string    `json:"status"`
	Name          string    `json:"name,omitempty"`
	TempPath      string    `json:"temp_path,omitempty"`
	Path          string    `json:"path,omitempty"`
	ExpectedSize  int64     `json:"expected_size,omitempty"`
	UploadedBytes int64     `json:"uploaded_bytes,omitempty"`
	Size          int64     `json:"size,omitempty"`
	SHA256        string    `json:"sha256,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type Manager struct {
	db      *store.Store
	dir     string
	baseURL string
	mu      sync.Mutex
}

func New(db *store.Store, dir, baseURL string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Manager{db: db, dir: dir, baseURL: strings.TrimRight(baseURL, "/")}, nil
}

func (m *Manager) Create(kind string) (Ticket, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var count int
	if err := m.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("upload_tickets")).ForEach(func(_, _ []byte) error { count++; return nil })
	}); err != nil {
		return Ticket{}, "", err
	}
	if count >= 32 {
		return Ticket{}, "", errors.New("too many outstanding upload tickets")
	}
	if kind != "video" && kind != "image" && kind != "audio" && kind != "zip" {
		return Ticket{}, "", errors.New("unsupported upload kind")
	}
	id, err := randomToken(18)
	if err != nil {
		return Ticket{}, "", err
	}
	token, err := randomToken(32)
	if err != nil {
		return Ticket{}, "", err
	}
	now := time.Now().UTC()
	t := Ticket{
		ID: id, TokenHash: tokenHash(token), Kind: kind,
		Status: "pending", CreatedAt: now, ExpiresAt: now.Add(ticketLifetime),
	}
	if err := save(m.db, t); err != nil {
		return Ticket{}, "", err
	}
	return t, m.baseURL + "/upload/" + token, nil
}

// HasToken reports whether this manager owns a live upload link token.
func (m *Manager) HasToken(token string) bool {
	t, err := m.getByToken(token)
	return err == nil && time.Now().Before(t.ExpiresAt)
}

func (m *Manager) Get(id string) (Ticket, error) {
	var t Ticket
	data, err := m.db.Get("upload_tickets", []byte(id))
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return t, err
	}
	return t, nil
}

func (m *Manager) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/upload/")
		parts := strings.SplitN(path, "/", 2)
		token := parts[0]
		action := ""
		if len(parts) == 2 {
			action = parts[1]
		}
		if token == "" || strings.Contains(token, "/") {
			http.NotFound(w, r)
			return
		}
		switch {
		case action == "" && r.Method == http.MethodGet:
			m.showUploadPage(w, r, token)
		case action == "init" && r.Method == http.MethodPost:
			m.initialize(w, r, token)
		case action == "chunk" && r.Method == http.MethodPut:
			m.receiveChunk(w, r, token)
		case action == "status" && r.Method == http.MethodGet:
			m.status(w, r, token)
		default:
			w.Header().Set("Allow", "GET, POST, PUT")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func (m *Manager) showUploadPage(w http.ResponseWriter, r *http.Request, token string) {
	t, err := m.getByToken(token)
	if err != nil || (t.Status != "pending" && t.Status != "uploading") || time.Now().After(t.ExpiresAt) {
		http.Error(w, "This upload link is invalid, expired or already used.", http.StatusGone)
		return
	}
	max := videoMaxBytes
	accept := ".mp4,.mov,.m4v"
	label := "Video"
	if t.Kind == "image" {
		max, accept, label = imageMaxBytes, ".jpg,.jpeg,.png,.webp", "Cover image"
	}
	if t.Kind == "audio" {
		max, accept, label = 8<<20, ".m4a,.mp3,.wav", "Avatar voice recording"
	}
	if t.Kind == "zip" {
		max, accept, label = 20<<20, ".zip", "Avatar code package"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	view := map[string]any{
		"Kind": label, "Accept": accept, "MaxBytes": max,
		"MaxHuman": humanBytes(uint64(max)), "ChunkBytes": chunkMaxBytes,
	}
	if webui.Render(w, 200, "upload", "", view) {
		return
	}
	_ = uploadTemplate.Execute(w, view)
}

func (m *Manager) initialize(w http.ResponseWriter, r *http.Request, token string) {
	t, err := m.getByToken(token)
	if err != nil || time.Now().After(t.ExpiresAt) || (t.Status != "pending" && t.Status != "uploading") {
		writeJSON(w, http.StatusGone, map[string]any{"error": "upload link is invalid, expired or already used"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var input struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid upload metadata"})
		return
	}
	name := filepath.Base(strings.ReplaceAll(input.Name, "\\", "/"))
	ext := strings.ToLower(filepath.Ext(name))
	max := videoMaxBytes
	if t.Kind == "image" {
		max = imageMaxBytes
	}
	if t.Kind == "audio" {
		max = 8 << 20
	}
	if t.Kind == "zip" {
		max = 20 << 20
	}
	if name == "." || name == "" || !allowedExtension(t.Kind, ext) || input.Size <= 0 || input.Size > max {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file name, format or size is not allowed"})
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, err = m.getByToken(token)
	if err != nil {
		writeJSON(w, http.StatusGone, map[string]any{"error": "upload link not found"})
		return
	}
	if t.Status == "uploading" {
		if t.Name != name || t.ExpectedSize != input.Size {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "an upload with different file metadata is already in progress"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"upload_id": t.ID, "status": t.Status, "uploaded_bytes": t.UploadedBytes, "expected_size": t.ExpectedSize})
		return
	}
	if t.Status != "pending" || time.Now().After(t.ExpiresAt) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "upload link is no longer available"})
		return
	}
	var reserved int64
	err = m.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("upload_tickets")).ForEach(func(_, raw []byte) error {
			var x Ticket
			if err := json.Unmarshal(raw, &x); err != nil {
				return err
			}
			reserved += x.ExpectedSize
			return nil
		})
	})
	if err != nil || reserved > maxReservedBytes-input.Size {
		writeJSON(w, http.StatusInsufficientStorage, map[string]any{"error": "temporary upload quota exceeded"})
		return
	}
	if err := ensureFreeSpace(m.dir, uint64(input.Size)+diskReserve); err != nil {
		writeJSON(w, http.StatusInsufficientStorage, map[string]any{"error": "not enough free disk space"})
		return
	}
	tempPath := filepath.Join(m.dir, t.ID+".part")
	f, err := os.OpenFile(tempPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "unable to create upload file"})
		return
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tempPath)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "unable to initialize upload file"})
		return
	}
	t.Name, t.ExpectedSize, t.TempPath, t.Status = name, input.Size, tempPath, "uploading"
	if err := save(m.db, t); err != nil {
		_ = os.Remove(tempPath)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "unable to persist upload state"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"upload_id": t.ID, "status": t.Status, "uploaded_bytes": 0, "expected_size": t.ExpectedSize})
}

func (m *Manager) receiveChunk(w http.ResponseWriter, r *http.Request, token string) {
	offset, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil || offset < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Upload-Offset header is required"})
		return
	}
	if r.ContentLength > chunkMaxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "chunk exceeds 8 MiB"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, chunkMaxBytes+1)
	m.mu.Lock()
	defer m.mu.Unlock()
	t, err := m.getByToken(token)
	if err != nil || t.Status != "uploading" || time.Now().After(t.ExpiresAt) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "upload session is not active"})
		return
	}
	if offset != t.UploadedBytes {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "offset mismatch", "uploaded_bytes": t.UploadedBytes, "expected_size": t.ExpectedSize})
		return
	}
	if err := ensureFreeSpace(m.dir, uint64(chunkMaxBytes)+diskReserve); err != nil {
		writeJSON(w, http.StatusInsufficientStorage, map[string]any{"error": "disk reserve reached"})
		return
	}
	f, err := os.OpenFile(t.TempPath, os.O_WRONLY, 0600)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "unable to open upload file"})
		return
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "unable to seek upload file"})
		return
	}
	limit := t.ExpectedSize - offset
	if limit > chunkMaxBytes {
		limit = chunkMaxBytes
	}
	n, copyErr := io.Copy(f, io.LimitReader(r.Body, limit+1))
	if copyErr != nil || n <= 0 || n > limit {
		_ = f.Truncate(offset)
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || n <= 0 || n > chunkMaxBytes || offset+n > t.ExpectedSize {
		if trunc, openErr := os.OpenFile(t.TempPath, os.O_WRONLY, 0600); openErr == nil {
			_ = trunc.Truncate(offset)
			_ = trunc.Close()
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "chunk write failed or chunk size is invalid", "uploaded_bytes": t.UploadedBytes})
		return
	}
	t.UploadedBytes += n
	if t.UploadedBytes == t.ExpectedSize {
		if err := m.finalize(&t); err != nil {
			_ = os.Remove(t.TempPath)
			t.Status = "failed"
			_ = save(m.db, t)
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "file signature does not match the selected media type", "uploaded_bytes": t.UploadedBytes})
			return
		}
	}
	if err := save(m.db, t); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "unable to save upload progress", "uploaded_bytes": t.UploadedBytes})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id": t.ID, "status": t.Status,
		"uploaded_bytes": t.UploadedBytes, "expected_size": t.ExpectedSize,
		"complete": t.Status == "uploaded", "sha256": t.SHA256,
	})
}

func (m *Manager) finalize(t *Ticket) error {
	f, err := os.Open(t.TempPath)
	if err != nil {
		return err
	}
	head := make([]byte, 12)
	n, readErr := f.Read(head)
	if readErr != nil && readErr != io.EOF {
		_ = f.Close()
		return readErr
	}
	if !validSignature(t.Kind, strings.ToLower(filepath.Ext(t.Name)), head[:n]) {
		_ = f.Close()
		return errors.New("media signature mismatch")
	}
	if t.Kind == "zip" {
		z, e := zip.OpenReader(t.TempPath)
		if e != nil {
			_ = f.Close()
			return e
		}
		var total uint64
		valid := len(z.File) > 0 && len(z.File) <= 4096
		for _, entry := range z.File {
			n := entry.Name
			if n == "" || strings.HasPrefix(n, "/") || strings.Contains(n, "\\") || strings.Contains(n, ":") || strings.Contains("/"+n+"/", "/../") || entry.Mode()&os.ModeSymlink != 0 || entry.UncompressedSize64 > 128<<20 || entry.UncompressedSize64 > 256<<20-total {
				valid = false
				break
			}
			total += entry.UncompressedSize64
		}
		_ = z.Close()
		if !valid {
			_ = f.Close()
			return errors.New("unsafe ZIP archive")
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(hash, f)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	info, err := os.Stat(t.TempPath)
	if err != nil {
		return err
	}
	if info.Size() != t.ExpectedSize {
		return errors.New("uploaded file size mismatch")
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	ext := strings.ToLower(filepath.Ext(t.Name))
	finalPath := filepath.Join(m.dir, t.ID+ext)
	if err := os.Rename(t.TempPath, finalPath); err != nil {
		return err
	}
	t.Path, t.Size, t.SHA256, t.Status = finalPath, t.ExpectedSize, sum, "uploaded"
	return nil
}

func (m *Manager) status(w http.ResponseWriter, r *http.Request, token string) {
	t, err := m.getByToken(token)
	if err != nil || time.Now().After(t.ExpiresAt) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "upload link expired"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id": t.ID, "status": t.Status, "uploaded_bytes": t.UploadedBytes,
		"expected_size": t.ExpectedSize, "complete": t.Status == "uploaded",
	})
}

func (m *Manager) getByToken(token string) (Ticket, error) {
	var found Ticket
	hash := tokenHash(token)
	err := m.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("upload_tickets"))
		if b == nil {
			return store.ErrNotFound
		}
		return b.ForEach(func(_, value []byte) error {
			var t Ticket
			if err := json.Unmarshal(value, &t); err != nil {
				return err
			}
			if t.TokenHash == hash {
				found = t
				return errFound
			}
			return nil
		})
	})
	if errors.Is(err, errFound) {
		return found, nil
	}
	if err != nil {
		return found, err
	}
	return found, store.ErrNotFound
}

func (m *Manager) Claim(id, path, sha string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, err := m.Get(id)
	if err != nil {
		return err
	}
	if t.Status != "uploaded" || time.Now().After(t.ExpiresAt) || t.Path != path || t.SHA256 != sha {
		return errors.New("file expired, changed or already claimed")
	}
	t.Status = "submitting"
	t.ExpiresAt = time.Now().Add(60 * time.Minute)
	return save(m.db, t)
}

func (m *Manager) MarkSubmitted(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, err := m.Get(id)
	if err != nil {
		return err
	}
	t.Status = "submitted_to_douyin"
	return save(m.db, t)
}

func (m *Manager) Cleanup(now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("upload_tickets"))
		if b == nil {
			return nil
		}
		var expired [][]byte
		var paths []string
		if err := b.ForEach(func(k, value []byte) error {
			var t Ticket
			if err := json.Unmarshal(value, &t); err != nil {
				return nil
			}
			if now.After(t.ExpiresAt) {
				expired = append(expired, append([]byte(nil), k...))
				if t.TempPath != "" {
					paths = append(paths, t.TempPath)
				}
				if t.Path != "" {
					paths = append(paths, t.Path)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		for _, key := range expired {
			if err := b.Delete(key); err != nil {
				return err
			}
		}
		for _, path := range paths {
			_ = os.Remove(path)
		}
		return nil
	})
}

var errFound = errors.New("found")

func save(db *store.Store, t Ticket) error {
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return db.Put("upload_tickets", []byte(t.ID), data)
}

func validSignature(kind, ext string, head []byte) bool {
	if kind == "zip" {
		return ext == ".zip" && len(head) >= 4 && string(head[:4]) == "PK\x03\x04"
	}
	if kind == "audio" {
		switch ext {
		case ".wav":
			return len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE"
		case ".m4a":
			return len(head) >= 8 && string(head[4:8]) == "ftyp"
		case ".mp3":
			return len(head) >= 3 && (string(head[:3]) == "ID3" || head[0] == 0xff && head[1]&0xe0 == 0xe0)
		}
		return false
	}
	if kind == "video" {
		return len(head) >= 8 && string(head[4:8]) == "ftyp"
	}
	switch ext {
	case ".jpg", ".jpeg":
		return len(head) >= 3 && head[0] == 0xff && head[1] == 0xd8 && head[2] == 0xff
	case ".png":
		return len(head) >= 8 && string(head[:8]) == "\x89PNG\r\n\x1a\n"
	case ".webp":
		return len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP"
	default:
		return false
	}
}

func allowedExtension(kind, ext string) bool {
	if kind == "zip" {
		return ext == ".zip"
	}
	if kind == "audio" {
		return ext == ".wav" || ext == ".mp3" || ext == ".m4a"
	}
	if kind == "video" {
		return ext == ".mp4" || ext == ".mov" || ext == ".m4v"
	}
	return ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp"
}

func ensureFreeSpace(path string, required uint64) error {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return err
	}
	if stat.Bavail*uint64(stat.Bsize) < required {
		return fmt.Errorf("insufficient free space")
	}
	return nil
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func humanBytes(n uint64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.2f GiB", float64(n)/(1<<30))
	}
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d bytes", n)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

var uploadTemplate = template.Must(template.New("upload").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Secure upload</title>
<body style="font:16px system-ui;background:#10141c;color:#edf2f7;min-height:100vh;display:grid;place-items:center;margin:0"><main style="width:min(520px,calc(100% - 32px));padding:28px;border:1px solid #303b4c;border-radius:18px;background:#18212d"><h1>Upload {{.Kind}}</h1><p style="color:#aab7c8">One-time link · 30 minutes · Maximum {{.MaxHuman}}. The file is transferred in 8 MiB chunks and can resume after a network interruption.</p><input id="file" required type="file" accept="{{.Accept}}" style="display:block;width:100%;padding:18px 0"><button id="start" style="width:100%;padding:13px;border:0;border-radius:9px;background:#65d49a;color:#0b2417;font-weight:700">Upload securely</button><progress id="progress" max="100" value="0" style="width:100%;margin-top:20px"></progress><p id="status" style="color:#aab7c8">Choose a file to begin.</p><pre id="result" style="white-space:pre-wrap;overflow-wrap:anywhere"></pre></main>
<script>
const token = location.pathname.split('/')[2];
const base = '/upload/' + token;
const chunkSize = {{.ChunkBytes}};
const fileInput = document.getElementById('file');
const button = document.getElementById('start');
const progress = document.getElementById('progress');
const statusEl = document.getElementById('status');
const resultEl = document.getElementById('result');
async function jsonRequest(url, options) {
  const response = await fetch(url, options);
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(data.error || ('HTTP ' + response.status));
  return data;
}
button.addEventListener('click', async () => {
  const file = fileInput.files && fileInput.files[0];
  if (!file) { statusEl.textContent = 'Select a file first.'; return; }
  button.disabled = true;
  fileInput.disabled = true;
  try {
    statusEl.textContent = 'Preparing upload…';
    const init = await jsonRequest(base + '/init', {
      method: 'POST', headers: {'Content-Type':'application/json'},
      body: JSON.stringify({name:file.name, size:file.size})
    });
    let offset = init.uploaded_bytes || 0;
    while (offset < file.size) {
      const end = Math.min(offset + chunkSize, file.size);

      let attempts = 0;
      while (true) {
        try {
          const data = await jsonRequest(base + '/chunk', {
            method: 'PUT', headers: {'Upload-Offset': String(offset)}, body: file.slice(offset, Math.min(offset + chunkSize, file.size))
          });
          offset = data.uploaded_bytes;
          break;
        } catch (err) {
          attempts++;
          if (attempts > 3) throw err;
          const current = await jsonRequest(base + '/status', {});
          offset = current.uploaded_bytes || 0;
          if (offset >= file.size) break;
          statusEl.textContent = 'Network interrupted; resuming at ' + offset + ' bytes…';
        }
      }
      progress.value = Math.floor((offset / file.size) * 100);
      statusEl.textContent = 'Uploaded ' + (offset / file.size * 100).toFixed(1) + '%';
    }
    const final = await jsonRequest(base + '/status', {});
    if (!final.complete) throw new Error('Upload did not complete; current offset ' + final.uploaded_bytes);
    progress.value = 100;
    statusEl.textContent = 'Upload complete. Return to Gemini and continue with this upload ID.';
    resultEl.textContent = 'Upload ID: ' + final.upload_id;
  } catch (err) {
    statusEl.textContent = 'Upload failed: ' + err.message + '. You can retry this page while the link is valid.';
    button.disabled = false;
    fileInput.disabled = false;
  }
});
</script></body></html>`))
