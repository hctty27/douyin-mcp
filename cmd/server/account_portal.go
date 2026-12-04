package main

import (
	"context"
	"github.com/hctty27/douyin-mcp/internal/webui"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/oauth"
)

type accountPortal struct {
	baseURL  string
	accounts *accounts.Manager
	oauth    *oauth.Server
	tenants  *tenantRegistry
}

type accountPortalView struct {
	Email, CreatedAt, DouyinStatus, DouyinExpiry, CSRF, BaseURL string
	NewToken, NewTokenName                                      string
	CanWrite, CanAvatar, CanMaintenance                         bool
	Clients                                                     []accountClientView
	Tokens                                                      []accountTokenView
}

type accountClientView struct {
	ID, Name, CreatedAt, Status string
}

type accountTokenView struct {
	ID, Name, CreatedAt, ExpiresAt string
}

func registerAccountPortal(mux *http.ServeMux, baseURL string, manager *accounts.Manager, authServer *oauth.Server, tenants *tenantRegistry) {
	p := &accountPortal{baseURL: strings.TrimRight(baseURL, "/"), accounts: manager, oauth: authServer, tenants: tenants}
	mux.HandleFunc("GET /account", p.page)
	mux.HandleFunc("POST /account/douyin-login", p.douyinLogin)
	mux.HandleFunc("POST /account/permissions", p.permissions)
	mux.HandleFunc("POST /account/tokens/create", p.createToken)
	mux.HandleFunc("POST /account/tokens/revoke", p.revokeToken)
	mux.HandleFunc("POST /account/clients/revoke", p.revokeClient)
}

func (p *accountPortal) currentUser(w http.ResponseWriter, r *http.Request) (accounts.User, bool) {
	user, err := p.accounts.CurrentUser(r)
	if err != nil {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "/login?return_to=%2Faccount", http.StatusSeeOther)
		} else {
			http.Error(w, "Login required", http.StatusUnauthorized)
		}
		return accounts.User{}, false
	}
	return user, true
}

func (p *accountPortal) postUser(w http.ResponseWriter, r *http.Request) (accounts.User, bool) {
	if r.Header.Get("Origin") != p.baseURL {
		http.Error(w, "Invalid origin", http.StatusForbidden)
		return accounts.User{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return accounts.User{}, false
	}
	user, ok := p.currentUser(w, r)
	if !ok {
		return accounts.User{}, false
	}
	if !p.accounts.ValidateCSRF(r, r.PostForm.Get("csrf")) {
		http.Error(w, "Invalid CSRF token", http.StatusForbidden)
		return accounts.User{}, false
	}
	return user, true
}

func (p *accountPortal) page(w http.ResponseWriter, r *http.Request) {
	user, ok := p.currentUser(w, r)
	if !ok {
		return
	}
	p.render(w, r, user, "", "")
}

func (p *accountPortal) render(w http.ResponseWriter, r *http.Request, user accounts.User, token, tokenName string) {
	app, err := p.tenants.Get(user.ID)
	if err != nil {
		http.Error(w, "Account workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	view := accountPortalView{
		Email: user.Email, CreatedAt: user.CreatedAt.Local().Format("2006-01-02 15:04"), BaseURL: p.baseURL,
		DouyinStatus: "未登录", DouyinExpiry: "—", CSRF: p.accounts.CSRFToken(r),
		NewToken: token, NewTokenName: tokenName,
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	if result, e := app.CLI.AuthStatus(ctx); e == nil {
		data, _ := result["data"].(map[string]any)
		if data["logged_in"] == true && data["credential_status"] == "valid" {
			view.DouyinStatus = "已登录"
		} else if data["reauthorization_required"] == true {
			view.DouyinStatus = "需要重新授权"
		}
		if expiry, ok := data["expires_at"].(string); ok && expiry != "" {
			view.DouyinExpiry = expiry
		}
	}
	cancel()

	policy, _ := oauth.New(app.DB, p.baseURL, "").GetAccountPolicy(user.ID)
	view.CanWrite = hasPermission(policy.Permissions, "write")
	view.CanAvatar = hasPermission(policy.Permissions, "avatar")
	view.CanMaintenance = hasPermission(policy.Permissions, "maintenance")

	clients, _ := p.oauth.ListClientsForUser(user.ID)
	for _, client := range clients {
		status := "未连接"
		if client.Revoked {
			status = "已撤销"
		} else if client.Active {
			status = "连接有效"
		}
		view.Clients = append(view.Clients, accountClientView{
			ID: client.ID, Name: client.Name, CreatedAt: client.CreatedAt.Local().Format("2006-01-02 15:04"), Status: status,
		})
	}
	tokens, _ := p.oauth.ListAPITokensForUser(user.ID)
	for _, item := range tokens {
		view.Tokens = append(view.Tokens, accountTokenView{
			ID: item.ID, Name: item.Name, CreatedAt: item.CreatedAt.Local().Format("2006-01-02 15:04"),
			ExpiresAt: item.ExpiresAt.Local().Format("2006-01-02 15:04"),
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if webui.Render(w, http.StatusOK, "account", p.baseURL, view) {
		return
	}
	_ = accountPageTemplate.Execute(w, view)
}

func (p *accountPortal) douyinLogin(w http.ResponseWriter, r *http.Request) {
	user, ok := p.postUser(w, r)
	if !ok {
		return
	}
	app, err := p.tenants.Get(user.ID)
	if err != nil {
		http.Error(w, "Account workspace unavailable", 503)
		return
	}
	_, result, err := app.BeginDouyinLogin(r.Context())
	if err != nil {
		http.Error(w, "无法启动抖音登录，请稍后重试。", 502)
		return
	}
	if link, ok := result["login_url"].(string); ok && strings.HasPrefix(link, p.baseURL+"/login/") {
		http.Redirect(w, r, link, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

func (p *accountPortal) permissions(w http.ResponseWriter, r *http.Request) {
	user, ok := p.postUser(w, r)
	if !ok {
		return
	}
	permissions := r.PostForm["permission"]
	if !hasPermission(permissions, "read") {
		http.Error(w, "Read permission is mandatory", 400)
		return
	}
	if hasPermission(permissions, "maintenance") {
		http.Error(w, "Maintenance is administrator-only", 403)
		return
	}
	app, err := p.tenants.Get(user.ID)
	if err != nil {
		http.Error(w, "Account workspace unavailable", 503)
		return
	}
	if err := oauth.New(app.DB, p.baseURL, "").SetAccountPermissions(user.ID, permissions); err != nil {
		http.Error(w, "Unable to update account permissions", 400)
		return
	}
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

func (p *accountPortal) createToken(w http.ResponseWriter, r *http.Request) {
	user, ok := p.postUser(w, r)
	if !ok {
		return
	}
	days := 90
	if value := r.PostForm.Get("days"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			http.Error(w, "Invalid token lifetime", 400)
			return
		}
		days = parsed
	}
	token, info, err := p.oauth.CreateAPITokenForUser(user.ID, r.PostForm.Get("name"), time.Duration(days)*24*time.Hour)
	if err != nil {
		http.Error(w, "Unable to create bearer token: "+err.Error(), 400)
		return
	}
	p.render(w, r, user, token, info.Name)
}

func (p *accountPortal) revokeToken(w http.ResponseWriter, r *http.Request) {
	user, ok := p.postUser(w, r)
	if !ok {
		return
	}
	if r.PostForm.Get("confirm") != "yes" {
		http.Error(w, "Explicit confirmation required", 400)
		return
	}
	if err := p.oauth.RevokeAPITokenForUser(user.ID, r.PostForm.Get("token_id")); err != nil {
		http.Error(w, "Unable to revoke token", 400)
		return
	}
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

func (p *accountPortal) revokeClient(w http.ResponseWriter, r *http.Request) {
	user, ok := p.postUser(w, r)
	if !ok {
		return
	}
	if r.PostForm.Get("confirm") != "yes" {
		http.Error(w, "Explicit confirmation required", 400)
		return
	}
	if err := p.oauth.RevokeClientForUser(user.ID, r.PostForm.Get("client_id")); err != nil {
		http.Error(w, "Unable to revoke connection", 400)
		return
	}
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

func hasPermission(list []string, permission string) bool {
	for _, value := range list {
		if value == permission {
			return true
		}
	}
	return false
}

var accountPageTemplate = template.Must(template.New("account").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>我的账号 · Douyin MCP</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#10141c;color:#edf2f7;font:15px system-ui,sans-serif}.wrap{width:min(920px,calc(100% - 32px));margin:36px auto}h1{font-size:28px;margin:4px 0 8px}h2{font-size:18px;margin:0 0 12px}.muted{color:#93a1b4;font-size:13px;line-height:1.6}.panel{background:#18212d;border:1px solid #303b4c;border-radius:14px;padding:22px;margin:18px 0}.top{display:flex;justify-content:space-between;gap:12px;align-items:center;flex-wrap:wrap}.button,button{display:inline-block;border:0;border-radius:8px;padding:10px 14px;background:#344153;color:#fff;text-decoration:none;font:inherit;cursor:pointer}.primary{background:#65d49a;color:#0b2417;font-weight:700}.danger{background:#7c3540}.status{color:#a7e6c2}.row{display:flex;gap:12px;justify-content:space-between;align-items:center;flex-wrap:wrap;padding:12px 0;border-top:1px solid #303b4c}.row:first-of-type{border-top:0}label{display:block;margin:10px 0 6px;color:#b8c5d5}input,select{max-width:100%;padding:10px;border:1px solid #44536a;border-radius:8px;background:#0e151e;color:#fff;font:inherit}input[type=checkbox]{width:auto}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(190px,1fr));gap:12px}.stat{padding:14px;border-radius:10px;background:#111923}.stat strong{display:block;font-size:20px;margin-top:6px}.token{overflow-wrap:anywhere;padding:12px;background:#0d241b;border:1px solid #397654;border-radius:9px;color:#b4f3cf}.form-row{display:flex;gap:10px;flex-wrap:wrap;align-items:end}.form-row>div{flex:1;min-width:180px}footer{color:#708096;font-size:12px;margin:28px 0}
</style></head><body><main class="wrap">
<div class="top"><div><span class="muted">DOUYIN MCP · USER WORKSPACE</span><h1>我的账号</h1><p class="muted">{{.Email}} · 注册于 {{.CreatedAt}}</p></div><form method="post" action="/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><button type="submit">退出登录</button></form></div>
<section class="panel"><h2>抖音账号</h2><div class="grid"><div class="stat"><span class="muted">授权状态</span><strong class="status">{{.DouyinStatus}}</strong></div><div class="stat"><span class="muted">凭证有效期</span><strong>{{.DouyinExpiry}}</strong></div></div><form method="post" action="/account/douyin-login"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="primary" type="submit" style="margin-top:14px">连接 / 重新登录我的抖音账号</button></form><p class="muted">每个邮箱账号使用独立的官方 CLI 授权目录、运行目录、上传空间和操作记录。登录其他用户不会访问此账号的抖音凭据。</p></section>
<section class="panel"><h2>我的工具权限</h2><p class="muted">权限仅作用于当前邮箱用户绑定的抖音账号。写入、AI 分身和维护能力默认关闭；开启后仍需每次在独立网页审批。</p><form method="post" action="/account/permissions"><input type="hidden" name="csrf" value="{{.CSRF}}"><input type="hidden" name="permission" value="read"><div class="grid"><label><input type="checkbox" checked disabled> 只读查询（始终允许）</label><label><input type="checkbox" name="permission" value="write" {{if .CanWrite}}checked{{end}}> 评论、回复和投稿</label><label><input type="checkbox" name="permission" value="avatar" {{if .CanAvatar}}checked{{end}}> AI 分身 / 高代码分身</label><label>官方 CLI 维护仅由管理员执行</label></div><button class="primary" type="submit" style="margin-top:14px">保存权限</button></form></section>
<section class="panel"><h2>AI 客户端连接</h2><p class="muted">ChatGPT、Gemini、Claude、QwenWork、豆包工作等客户端授权后，只能访问当前邮箱用户自己的抖音账号。撤销连接只影响当前用户。</p>{{range .Clients}}<div class="row"><div><strong>{{.Name}}</strong><div class="muted">{{.CreatedAt}} · {{.Status}}</div></div>{{if ne .Status "已撤销"}}<form method="post" action="/account/clients/revoke"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="client_id" value="{{.ID}}"><input type="hidden" name="confirm" value="yes"><button class="danger" type="submit">撤销连接</button></form>{{end}}</div>{{else}}<p class="muted">尚无 AI 客户端连接。请从 AI 客户端添加远程 MCP 服务并完成 OAuth 授权。</p>{{end}}</section>
<section class="panel"><h2>自定义 Bearer Token</h2><p class="muted">用于支持自定义 Authorization Header 的客户端。每个令牌只属于当前用户，数据库仅保存令牌哈希。</p>{{if .NewToken}}<div class="token"><strong>新令牌（只显示一次，请立即复制）</strong><p>{{.NewTokenName}}</p><code>{{.NewToken}}</code></div>{{end}}<form class="form-row" method="post" action="/account/tokens/create"><input type="hidden" name="csrf" value="{{.CSRF}}"><div><label for="token-name">连接名称</label><input id="token-name" name="name" maxlength="80" placeholder="例如 QwenWork" required></div><div><label for="token-days">有效期</label><select id="token-days" name="days"><option value="30">30 天</option><option value="90" selected>90 天</option><option value="180">180 天</option><option value="365">365 天</option></select></div><button type="submit">生成令牌</button></form>{{range .Tokens}}<div class="row"><div><strong>{{.Name}}</strong><div class="muted">创建：{{.CreatedAt}} · 到期：{{.ExpiresAt}}</div></div><form method="post" action="/account/tokens/revoke"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="token_id" value="{{.ID}}"><input type="hidden" name="confirm" value="yes"><button class="danger" type="submit">撤销令牌</button></form></div>{{else}}<p class="muted">当前没有自定义令牌。</p>{{end}}</section>
<section class="panel"><h2>MCP 服务地址</h2><p class="muted">将以下地址添加到支持远程 MCP 的 AI 客户端，授权时请使用当前邮箱账号。</p><div class="row"><strong>Streamable HTTP</strong><code>{{.BaseURL}}/mcp</code></div></section>
<footer>Douyin MCP · 每个用户的数据、抖音凭据和权限独立隔离。邮箱未验证，当前版本不提供自助找回密码。</footer>
</main></body></html>`))
