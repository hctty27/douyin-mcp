package accounts

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hctty27/douyin-mcp/internal/webui"
	"html/template"
	"net/http"
	"net/mail"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/argon2"

	"github.com/hctty27/douyin-mcp/internal/store"
)

const (
	UserCookie      = "__Host-douyin-user"
	sessionLifetime = 30 * 24 * time.Hour
	argonMemory     = uint32(19 * 1024)
	argonIterations = uint32(2)
	argonParallel   = uint8(1)
	argonKeyLength  = uint32(32)
)

var (
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrLoginRateLimited   = errors.New("too many login attempts")
	ErrInvalidEmail       = errors.New("invalid email address")
	ErrInvalidPassword    = errors.New("password must contain 12-128 characters")
	ErrUserUnavailable    = errors.New("user unavailable")
)

type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Disabled  bool      `json:"disabled,omitempty"`
}

type userRecord struct {
	User
	PasswordHash string `json:"password_hash"`
}

type sessionRecord struct {
	UserID    string    `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type loginAttempt struct {
	Failures int
	Blocked  time.Time
}

type Manager struct {
	db       *store.Store
	baseURL  string
	mu       sync.Mutex
	attempts map[string]loginAttempt
}

func New(db *store.Store, baseURL string) *Manager {
	return &Manager{db: db, baseURL: strings.TrimRight(baseURL, "/"), attempts: make(map[string]loginAttempt)}
}

func (m *Manager) Register(email, password string) (User, error) {
	var empty User
	email, err := normalizeEmail(email)
	if err != nil {
		return empty, err
	}
	if !validPassword(password) {
		return empty, ErrInvalidPassword
	}
	hash, err := hashPassword(password)
	if err != nil {
		return empty, err
	}
	id, err := randomToken(18)
	if err != nil {
		return empty, err
	}
	now := time.Now().UTC()
	record := userRecord{
		User:         User{ID: id, Email: email, Role: "user", CreatedAt: now, UpdatedAt: now},
		PasswordHash: hash,
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return empty, err
	}
	err = m.db.Update(func(tx *bolt.Tx) error {
		emails := tx.Bucket([]byte("user_emails"))
		if emails.Get([]byte(email)) != nil {
			return ErrEmailTaken
		}
		if err := tx.Bucket([]byte("users")).Put([]byte(id), raw); err != nil {
			return err
		}
		return emails.Put([]byte(email), []byte(id))
	})
	if err != nil {
		return empty, err
	}
	return record.User, nil
}

func (m *Manager) Authenticate(email, password string) (User, error) {
	var empty User
	email, err := normalizeEmail(email)
	if err != nil || password == "" || len(password) > 1024 {
		return empty, ErrInvalidCredentials
	}
	m.mu.Lock()
	attempt := m.attempts[email]
	if time.Now().Before(attempt.Blocked) {
		m.mu.Unlock()
		return empty, ErrLoginRateLimited
	}
	m.mu.Unlock()

	id, err := m.db.Get("user_emails", []byte(email))
	if err != nil {
		m.recordFailure(email)
		return empty, ErrInvalidCredentials
	}
	raw, err := m.db.Get("users", id)
	var record userRecord
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Disabled || !verifyPassword(password, record.PasswordHash) {
		m.recordFailure(email)
		return empty, ErrInvalidCredentials
	}
	m.mu.Lock()
	delete(m.attempts, email)
	m.mu.Unlock()
	return record.User, nil
}

func (m *Manager) ListUsers() ([]User, error) {
	var out []User
	err := m.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("users")).ForEach(func(_, raw []byte) error {
			var record userRecord
			if err := json.Unmarshal(raw, &record); err != nil {
				return err
			}
			if !record.Disabled {
				out = append(out, record.User)
			}
			return nil
		})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, err
}

func (m *Manager) UserByID(id string) (User, error) {
	var user User
	raw, err := m.db.Get("users", []byte(id))
	if err != nil {
		return user, err
	}
	var record userRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return user, err
	}
	if record.Disabled {
		return user, ErrUserUnavailable
	}
	return record.User, nil
}

func (m *Manager) CreateSession(w http.ResponseWriter, userID string) error {
	if _, err := m.UserByID(userID); err != nil {
		return err
	}
	token, err := randomToken(32)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	record := sessionRecord{UserID: userID, CreatedAt: now, ExpiresAt: now.Add(sessionLifetime)}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := m.db.Put("user_sessions", []byte(hashToken(token)), raw); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: UserCookie, Value: token, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Expires: record.ExpiresAt, MaxAge: int(sessionLifetime.Seconds()),
	})
	return nil
}

func (m *Manager) CurrentUser(r *http.Request) (User, error) {
	var user User
	cookie, err := r.Cookie(UserCookie)
	if err != nil || cookie.Value == "" {
		return user, ErrUserUnavailable
	}
	key := []byte(hashToken(cookie.Value))
	raw, err := m.db.Get("user_sessions", key)
	if err != nil {
		return user, ErrUserUnavailable
	}
	var session sessionRecord
	if json.Unmarshal(raw, &session) != nil || !time.Now().Before(session.ExpiresAt) {
		_ = m.db.Delete("user_sessions", key)
		return user, ErrUserUnavailable
	}
	return m.UserByID(session.UserID)
}

func (m *Manager) CSRFToken(r *http.Request) string {
	cookie, err := r.Cookie(UserCookie)
	if err != nil || cookie.Value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(cookie.Value))
	_, _ = mac.Write([]byte("douyin-mcp-user-csrf-v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (m *Manager) ValidateCSRF(r *http.Request, submitted string) bool {
	expected := m.CSRFToken(r)
	return expected != "" && submitted != "" && subtle.ConstantTimeCompare([]byte(expected), []byte(submitted)) == 1
}

func (m *Manager) SameOrigin(r *http.Request) bool {
	return r.Header.Get("Origin") == m.baseURL
}

func (m *Manager) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(UserCookie); err == nil && cookie.Value != "" {
		_ = m.db.Delete("user_sessions", []byte(hashToken(cookie.Value)))
	}
	http.SetCookie(w, &http.Cookie{
		Name: UserCookie, Value: "", Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0),
	})
}

func (m *Manager) RegisterHTTPHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /register", m.registerPage)
	mux.HandleFunc("POST /register", m.register)
	mux.HandleFunc("GET /login", m.loginPage)
	mux.HandleFunc("POST /login", m.login)
	mux.HandleFunc("POST /logout", m.logout)
}

func (m *Manager) registerPage(w http.ResponseWriter, r *http.Request) {
	m.renderAuth(w, http.StatusOK, authView{Page: "register", ReturnTo: safeReturnTo(r.URL.Query().Get("return_to"))})
}

func (m *Manager) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, err := m.CurrentUser(r); err == nil {
		http.Redirect(w, r, safeReturnTo(r.URL.Query().Get("return_to")), http.StatusSeeOther)
		return
	}
	m.renderAuth(w, http.StatusOK, authView{Page: "login", ReturnTo: safeReturnTo(r.URL.Query().Get("return_to"))})
}

func (m *Manager) register(w http.ResponseWriter, r *http.Request) {
	if !m.sameOriginPost(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		m.renderAuth(w, http.StatusBadRequest, authView{Page: "register", Error: "注册信息无效。"})
		return
	}
	user, err := m.Register(r.PostForm.Get("email"), r.PostForm.Get("password"))
	if err != nil {
		message := "注册失败，请检查邮箱和密码。"
		if errors.Is(err, ErrEmailTaken) {
			message = "该邮箱已经注册，请直接登录。"
		} else if errors.Is(err, ErrInvalidPassword) {
			message = "密码长度必须为 12–128 个字符。"
		} else if errors.Is(err, ErrInvalidEmail) {
			message = "请输入有效的邮箱地址。"
		}
		m.renderAuth(w, http.StatusBadRequest, authView{Page: "register", Error: message, ReturnTo: safeReturnTo(r.PostForm.Get("return_to"))})
		return
	}
	if err := m.CreateSession(w, user.ID); err != nil {
		http.Error(w, "无法创建登录会话", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, safeReturnTo(r.PostForm.Get("return_to")), http.StatusSeeOther)
}

func (m *Manager) login(w http.ResponseWriter, r *http.Request) {
	if !m.sameOriginPost(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		m.renderAuth(w, http.StatusBadRequest, authView{Page: "login", Error: "登录信息无效。"})
		return
	}
	user, err := m.Authenticate(r.PostForm.Get("email"), r.PostForm.Get("password"))
	if err != nil {
		status := http.StatusUnauthorized
		if errors.Is(err, ErrLoginRateLimited) {
			status = http.StatusTooManyRequests
			w.Header().Set("Retry-After", "60")
		}
		m.renderAuth(w, status, authView{Page: "login", Error: "邮箱或密码不正确，或登录暂时受限。", ReturnTo: safeReturnTo(r.PostForm.Get("return_to"))})
		return
	}
	if err := m.CreateSession(w, user.ID); err != nil {
		http.Error(w, "无法创建登录会话", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, safeReturnTo(r.PostForm.Get("return_to")), http.StatusSeeOther)
}

func (m *Manager) logout(w http.ResponseWriter, r *http.Request) {
	if !m.sameOriginPost(w, r) {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	if _, err := m.CurrentUser(r); err != nil || !m.ValidateCSRF(r, r.PostForm.Get("csrf")) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	m.Logout(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (m *Manager) sameOriginPost(w http.ResponseWriter, r *http.Request) bool {
	setPrivateHeaders(w)
	if r.Method != http.MethodPost || !m.SameOrigin(r) {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return false
	}
	return true
}

func (m *Manager) renderAuth(w http.ResponseWriter, status int, view authView) {
	setPrivateHeaders(w)
	if webui.Render(w, status, view.Page, "", view) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = authPage.Execute(w, view)
}

func setPrivateHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
}

type authView struct {
	Page     string
	Error    string
	ReturnTo string
}

func normalizeEmail(email string) (string, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if len(email) < 3 || len(email) > 254 || strings.ContainsAny(email, "\r\n\t ") {
		return "", ErrInvalidEmail
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || !strings.Contains(email, "@") {
		return "", ErrInvalidEmail
	}
	return email, nil
}

func validPassword(password string) bool {
	n := len([]rune(password))
	return n >= 12 && n <= 128 && len(password) <= 1024
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallel, argonKeyLength)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonIterations, argonParallel,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

func verifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	var memory, iterations uint32
	var parallel uint8
	for _, item := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(item, "=", 2)
		if len(kv) != 2 {
			return false
		}
		switch kv[0] {
		case "m":
			n, err := strconv.ParseUint(kv[1], 10, 32)
			if err != nil {
				return false
			}
			memory = uint32(n)
		case "t":
			n, err := strconv.ParseUint(kv[1], 10, 32)
			if err != nil {
				return false
			}
			iterations = uint32(n)
		case "p":
			n, err := strconv.ParseUint(kv[1], 10, 8)
			if err != nil {
				return false
			}
			parallel = uint8(n)
		default:
			return false
		}
	}
	if memory < 8*1024 || memory > 128*1024 || iterations < 1 || iterations > 6 || parallel < 1 || parallel > 4 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 16 || len(salt) > 64 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) < 16 || len(expected) > 64 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, parallel, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func (m *Manager) recordFailure(email string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	attempt := m.attempts[email]
	attempt.Failures++
	if attempt.Failures >= 5 {
		attempt.Failures = 0
		attempt.Blocked = time.Now().Add(time.Minute)
	}
	m.attempts[email] = attempt
}

func randomToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func safeReturnTo(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "/account"
	}
	u, err := url.Parse(value)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.ContainsAny(value, "\r\n\\") {
		return "/account"
	}
	return value
}

var authPage = template.Must(template.New("auth").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{if eq .Page "register"}}创建账号{{else}}登录{{end}} · Douyin MCP</title>
<style>
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;background:#10141c;color:#edf2f7;font:16px system-ui,sans-serif}
main{width:min(420px,calc(100% - 32px));padding:30px;border:1px solid #303b4c;border-radius:18px;background:#18212d}
h1{font-size:24px;margin:0 0 8px}p{color:#aab7c8;line-height:1.55}.muted{font-size:13px;color:#8493a7}
label{display:block;font-size:14px;margin:16px 0 7px}input{width:100%;padding:13px;border:1px solid #44536a;border-radius:9px;background:#0e151e;color:#fff;font:inherit}
button{width:100%;padding:13px;border:0;border-radius:9px;margin-top:20px;font-weight:700;cursor:pointer;background:#65d49a;color:#0b2417}
a{color:#8ec8ff}.error{padding:10px;border-radius:8px;background:#4b2028;color:#ffd5d9}
</style></head><body><main><h1>{{if eq .Page "register"}}创建账号{{else}}登录 Douyin MCP{{end}}</h1>
<p>{{if eq .Page "register"}}使用邮箱和密码注册。无需邮箱验证码。{{else}}使用已注册的邮箱和密码登录。{{end}}</p>
{{if .Error}}<div class="error">{{.Error}}</div>{{end}}
<form method="post" action="/{{.Page}}" autocomplete="on">
<input type="hidden" name="return_to" value="{{.ReturnTo}}">
<label for="email">邮箱</label><input id="email" name="email" type="email" maxlength="254" autocomplete="email" required>
<label for="password">密码</label><input id="password" name="password" type="password" minlength="12" maxlength="128" autocomplete="{{if eq .Page "register"}}new-password{{else}}current-password{{end}}" required>
<button type="submit">{{if eq .Page "register"}}注册并登录{{else}}登录{{end}}</button>
</form>
<p class="muted">{{if eq .Page "register"}}已有账号？<a href="/login">立即登录</a>{{else}}还没有账号？<a href="/register">创建账号</a>{{end}}</p>
<p class="muted">邮箱不会发送验证码。请使用可长期记住的邮箱；当前版本暂不提供邮箱验证和自助找回密码。</p>
</main></body></html>`))
