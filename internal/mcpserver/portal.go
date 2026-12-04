package mcpserver

import (
	"context"
	"embed"
	"encoding/json"
	"html/template"
	"net/http"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	bolt "go.etcd.io/bbolt"
)

//go:embed portal/*.html portal/*.css
var portalFS embed.FS

var portalTemplates = template.Must(template.ParseFS(portalFS, "portal/*.html"))

const adminCookie = "__Host-douyin-admin"

type portal struct {
	app      *Server
	oauth    *oauth.Server
	mu       sync.Mutex
	token    string
	expires  time.Time
	blocked  time.Time
	failures int
}

type portalView struct {
	Base, Page, Error, Version, Account, Expiry string
	Clients, Pending, Approved, Uploads         int
	Connections                                 []portalClient
	Events                                      []portalAudit
}

type portalClient struct {
	ID, Name, CreatedAt, LastSeen, Status string
	CanWrite, CanAvatar, CanMaintenance   bool
}

type portalAudit struct {
	At, Client, Tool, Permission, Outcome string
	StatusCode                            int
	DurationMS                            int64
}

func (s *Server) RegisterPortal(mux *http.ServeMux, oauthServer *oauth.Server) {
	p := &portal{app: s, oauth: oauthServer}
	mux.HandleFunc("GET /{$}", p.public)
	mux.HandleFunc("GET /docs", p.public)
	mux.HandleFunc("GET /portal.css", p.css)
	mux.HandleFunc("GET /admin", p.admin)
	mux.HandleFunc("GET /admin/audit", p.audit)
	mux.HandleFunc("POST /admin/login", p.login)
	mux.HandleFunc("POST /admin/logout", p.logout)
	mux.HandleFunc("POST /admin/douyin-login", p.douyinLogin)
	mux.HandleFunc("POST /admin/clients/permissions", p.setPermissions)
	mux.HandleFunc("POST /admin/clients/revoke", p.revokeClient)
}

func (p *portal) headers(w http.ResponseWriter, private bool) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if private {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		w.Header().Set("CDN-Cache-Control", "no-store")
	}
}

func (p *portal) render(w http.ResponseWriter, code int, v portalView) {
	private := v.Page == "admin" || v.Page == "audit" || v.Page == "login"
	p.headers(w, private)
	v.Base = p.app.BaseURL
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = portalTemplates.ExecuteTemplate(w, "page", v)
}

func (p *portal) public(w http.ResponseWriter, r *http.Request) {
	page := "home"
	if r.URL.Path == "/docs" {
		page = "docs"
	}
	p.render(w, 200, portalView{Page: page})
}

func (p *portal) css(w http.ResponseWriter, r *http.Request) {
	b, e := portalFS.ReadFile("portal/style.css")
	if e != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(b)
}

func (p *portal) authorized(r *http.Request) bool {
	c, e := r.Cookie(adminCookie)
	if e != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Now().Before(p.expires) && sameSecret(c.Value, p.token)
}

func (p *portal) loadView(r *http.Request, page string) portalView {
	v := portalView{Page: page, Version: "未获取", Account: "未核实", Expiry: "—"}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	if b, e := exec.CommandContext(ctx, p.app.CLI.Binary, "--version").Output(); e == nil {
		v.Version = strings.TrimSpace(strings.TrimPrefix(string(b), "douyin-open-cli version "))
	}
	cancel()

	if p.app.accountMu.TryLock() {
		ctx, cancel = context.WithTimeout(r.Context(), 5*time.Second)
		if result, e := p.app.CLI.AuthStatus(ctx); e == nil {
			d, _ := result["data"].(map[string]any)
			if d["logged_in"] == true && d["credential_status"] == "valid" {
				v.Account = "已登录"
			} else {
				v.Account = "需要登录或重新授权"
			}
			if exp, ok := d["expires_at"].(string); ok && exp != "" {
				v.Expiry = exp
			}
		}
		cancel()
		p.app.accountMu.Unlock()
	}

	clients, _ := p.oauth.ListClients()
	v.Clients = len(clients)
	lastSeen := map[string]time.Time{}
	events := p.listAudit(100)
	for _, e := range events {
		if e.ClientID != "" && lastSeen[e.ClientID].IsZero() {
			lastSeen[e.ClientID] = e.At
		}
	}
	for _, c := range clients {
		pc := portalClient{ID: c.ID, Name: c.Name, CreatedAt: formatTime(c.CreatedAt), Status: "未授权"}
		if c.Revoked {
			pc.Status = "已撤销"
		} else if c.Active {
			pc.Status = "授权有效"
		}
		pc.CanWrite = c.LegacyAll || hasPermission(c.Permissions, "write")
		pc.CanAvatar = c.LegacyAll || hasPermission(c.Permissions, "avatar")
		pc.CanMaintenance = c.LegacyAll || hasPermission(c.Permissions, "maintenance")
		if t := lastSeen[c.ID]; !t.IsZero() {
			pc.LastSeen = formatTime(t)
		}
		if len(v.Connections) < 50 {
			v.Connections = append(v.Connections, pc)
		}
	}
	sort.Slice(v.Connections, func(i, j int) bool { return v.Connections[i].CreatedAt > v.Connections[j].CreatedAt })

	_ = p.app.DB.View(func(tx *bolt.Tx) error {
		_ = tx.Bucket([]byte("pending_writes")).ForEach(func(_, raw []byte) error {
			var record pendingWrite
			if json.Unmarshal(raw, &record) == nil && time.Now().Before(record.ExpiresAt) {
				if record.Status == "pending" {
					v.Pending++
				}
				if record.Status == "approved" {
					v.Approved++
				}
			}
			return nil
		})
		_ = tx.Bucket([]byte("upload_tickets")).ForEach(func(_, raw []byte) error {
			var ticket struct {
				Status    string    `json:"status"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if json.Unmarshal(raw, &ticket) == nil && ticket.Status == "uploaded" && time.Now().Before(ticket.ExpiresAt) {
				v.Uploads++
			}
			return nil
		})
		return nil
	})
	return v
}

func hasPermission(list []string, permission string) bool {
	for _, v := range list {
		if v == permission {
			return true
		}
	}
	return false
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func (p *portal) listAudit(limit int) []auditEvent {
	var out []auditEvent
	_ = p.app.DB.View(func(tx *bolt.Tx) error {
		c := tx.Bucket([]byte("audit_events")).Cursor()
		for k, v := c.Last(); k != nil && len(out) < limit; k, v = c.Prev() {
			var event auditEvent
			if json.Unmarshal(v, &event) == nil {
				out = append(out, event)
			}
		}
		return nil
	})
	return out
}

func (p *portal) viewAudit(events []auditEvent) []portalAudit {
	out := make([]portalAudit, 0, len(events))
	for _, e := range events {
		out = append(out, portalAudit{
			At: formatTime(e.At), Client: e.ClientName, Tool: e.Tool,
			Permission: e.Permission, Outcome: e.Outcome,
			StatusCode: e.StatusCode, DurationMS: e.DurationMS,
		})
	}
	return out
}

func (p *portal) admin(w http.ResponseWriter, r *http.Request) {
	if !p.authorized(r) {
		p.render(w, 200, portalView{Page: "login"})
		return
	}
	p.render(w, 200, p.loadView(r, "admin"))
}

func (p *portal) audit(w http.ResponseWriter, r *http.Request) {
	if !p.authorized(r) {
		p.render(w, 200, portalView{Page: "login"})
		return
	}
	v := p.loadView(r, "audit")
	v.Events = p.viewAudit(p.listAudit(100))
	p.render(w, 200, v)
}

func (p *portal) form(w http.ResponseWriter, r *http.Request) bool {
	p.headers(w, true)
	if r.Header.Get("Origin") != p.app.BaseURL {
		http.Error(w, "Invalid origin", 403)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if e := r.ParseForm(); e != nil {
		http.Error(w, "Invalid form", 400)
		return false
	}
	return true
}

func (p *portal) login(w http.ResponseWriter, r *http.Request) {
	if !p.form(w, r) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Now().Before(p.blocked) {
		w.Header().Set("Retry-After", "60")
		p.render(w, 429, portalView{Page: "login", Error: "尝试次数过多，请一分钟后重试。"})
		return
	}
	if !sameSecret(r.PostForm.Get("password"), p.app.OwnerPassword) {
		p.failures++
		if p.failures >= 5 {
			p.failures = 0
			p.blocked = time.Now().Add(time.Minute)
		}
		p.render(w, 401, portalView{Page: "login", Error: "管理密码错误。"})
		return
	}
	token, e := loginToken()
	if e != nil {
		http.Error(w, "Session unavailable", 500)
		return
	}
	p.failures = 0
	p.token = token
	p.expires = time.Now().Add(8 * time.Hour)
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: p.expires})
	http.Redirect(w, r, "/admin", 303)
}

func (p *portal) logout(w http.ResponseWriter, r *http.Request) {
	if !p.form(w, r) {
		return
	}
	if !p.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	p.mu.Lock()
	c, _ := r.Cookie(adminCookie)
	if c != nil && sameSecret(c.Value, p.token) {
		p.token = ""
		p.expires = time.Time{}
	}
	p.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(w, r, "/admin", 303)
}

func (p *portal) douyinLogin(w http.ResponseWriter, r *http.Request) {
	if !p.form(w, r) {
		return
	}
	if !p.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	_, v, e := p.app.authLoginBegin(r.Context())
	if e != nil {
		http.Error(w, "无法检查抖音登录状态，请稍后重试。", 502)
		return
	}
	if link, ok := v["login_url"].(string); ok && strings.HasPrefix(link, p.app.BaseURL+"/login/") {
		http.Redirect(w, r, link, 303)
		return
	}
	http.Redirect(w, r, "/admin", 303)
}

func (p *portal) setPermissions(w http.ResponseWriter, r *http.Request) {
	if !p.form(w, r) {
		return
	}
	if !p.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	id := r.PostForm.Get("client_id")
	if len(id) < 24 || len(id) > 64 {
		http.Error(w, "Invalid client", 400)
		return
	}
	permissions := r.PostForm["permission"]
	if !hasPermission(permissions, "read") {
		http.Error(w, "Read permission is mandatory", 400)
		return
	}
	if err := p.oauth.SetClientPermissions(id, permissions); err != nil {
		http.Error(w, "Unable to update client permissions", 400)
		return
	}
	p.app.recordAudit(auditEvent{ClientName: "owner", Tool: "admin.client.permissions.update", Permission: "admin", Outcome: "success", StatusCode: 200})
	http.Redirect(w, r, "/admin", 303)
}

func (p *portal) revokeClient(w http.ResponseWriter, r *http.Request) {
	if !p.form(w, r) {
		return
	}
	if !p.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.PostForm.Get("confirm") != "yes" {
		http.Error(w, "Explicit confirmation required", 400)
		return
	}
	id := r.PostForm.Get("client_id")
	if len(id) < 24 || len(id) > 64 {
		http.Error(w, "Invalid client", 400)
		return
	}
	if err := p.oauth.RevokeClient(id); err != nil {
		http.Error(w, "Unable to revoke client", 400)
		return
	}
	p.app.recordAudit(auditEvent{ClientName: "owner", Tool: "admin.client.revoke", Permission: "admin", Outcome: "success", StatusCode: 200})
	http.Redirect(w, r, "/admin", 303)
}
