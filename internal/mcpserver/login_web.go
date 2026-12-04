package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/hctty27/douyin-mcp/internal/webui"
	"html/template"
	"image/png"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// One active login for the single-owner deployment, held only in memory.
type webLogin struct {
	token, browser, nonce string
	expires, nextPoll     time.Time
	interval              time.Duration
	image                 []byte
	failures              int
}

const loginLinkTTL = 5 * time.Minute
const loginCookie = "__Secure-douyin-login"

func loginToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func sameSecret(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func (s *Server) expireLogin(p *webLogin) {
	time.AfterFunc(time.Until(p.expires), func() {
		s.accountMu.Lock()
		defer s.accountMu.Unlock()
		if s.login == p && !time.Now().Before(p.expires) {
			s.login = nil
		}
	})
}
func (s *Server) authLoginBegin(ctx context.Context) (*mcp.CallToolResult, map[string]any, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	status, err := s.CLI.AuthStatus(ctx)
	if err != nil {
		return nil, nil, err
	}
	data, _ := status["data"].(map[string]any)
	if data["logged_in"] == true && data["reauthorization_required"] != true {
		s.login = nil
		return nil, map[string]any{"ok": true, "status": "success", "logged_in": true}, nil
	}
	if s.login == nil || !time.Now().Before(s.login.expires) {
		token, err := loginToken()
		if err != nil {
			return nil, nil, err
		}
		s.login = &webLogin{token: token, expires: time.Now().Add(loginLinkTTL)}
		s.expireLogin(s.login)
	}
	link := s.BaseURL + "/login/" + s.login.token
	message := "请打开私人扫码登录页面：" + link + " 。"
	if s.Accounts == nil || s.UserID == "owner" {
		message += "在网页输入服务器管理密码后扫码，点击「已扫码，开始检测」。不要在聊天中输入密码。"
	} else {
		message += "请使用当前已登录的邮箱账号打开页面，扫码后点击「已扫码，开始检测」。"
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: message}}}, map[string]any{"ok": true, "status": "browser_login_required", "login_url": link, "expires_at": s.login.expires.Format(time.RFC3339), "instructions": message}, nil
}
func (s *Server) HasLoginToken(token string) bool {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	return s.login != nil && sameSecret(token, s.login.token) && time.Now().Before(s.login.expires)
}

func (s *Server) LoginHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store, max-age=0")
		w.Header().Set("CDN-Cache-Control", "no-store")
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Referrer-Policy", "strict-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/login/"), "/")
		if len(parts) < 1 || len(parts) > 2 || len(parts[0]) != 43 {
			http.NotFound(w, r)
			return
		}
		action := ""
		if len(parts) == 2 {
			action = parts[1]
		}
		if !(action == "" && (r.Method == "GET" || r.Method == "POST") || action == "poll" && r.Method == "POST") {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if r.Method == "POST" && r.Header.Get("Origin") != s.BaseURL {
			http.Error(w, "Invalid origin", 403)
			return
		}
		if r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Invalid form", 400)
				return
			}
		}
		userCSRF := ""
		userMode := s.Accounts != nil && s.UserID != "owner"
		if userMode {
			user, err := s.Accounts.CurrentUser(r)
			if err != nil {
				if r.Method == "GET" {
					returnTo := r.URL.RequestURI()
					http.Redirect(w, r, "/login?return_to="+url.QueryEscape(returnTo), http.StatusSeeOther)
				} else {
					http.Error(w, "Login required", http.StatusUnauthorized)
				}
				return
			}
			if user.ID != s.UserID {
				http.Error(w, "This login link belongs to another user account", http.StatusForbidden)
				return
			}
			userCSRF = s.Accounts.CSRFToken(r)
			if r.Method == "POST" {
				submitted := r.Header.Get("X-CSRF-Token")
				if action == "" {
					submitted = r.PostForm.Get("csrf")
				}
				if !s.Accounts.ValidateCSRF(r, submitted) {
					http.Error(w, "Invalid CSRF token", http.StatusForbidden)
					return
				}
			}
		}
		if !s.accountMu.TryLock() {
			w.Header().Set("Retry-After", "3")
			http.Error(w, "Service busy, retry shortly", 503)
			return
		}
		defer s.accountMu.Unlock()
		p := s.login
		if p == nil || !sameSecret(parts[0], p.token) || !time.Now().Before(p.expires) {
			if p != nil && !time.Now().Before(p.expires) {
				s.login = nil
			}
			http.Error(w, "登录链接已过期或失效，请在 AI 客户端 重新发起登录。", 410)
			return
		}
		path := "/login/" + p.token
		cookie, _ := r.Cookie(loginCookie)
		verified := cookie != nil && sameSecret(cookie.Value, p.browser)
		if action == "poll" {
			if !verified || len(p.image) == 0 {
				http.Error(w, "Unauthorized", 401)
				return
			}
			if time.Now().Before(p.nextPoll) {
				w.Header().Set("Retry-After", strconv.Itoa(int(time.Until(p.nextPoll).Seconds())+1))
				loginJSON(w, 429, "pending", int(p.interval.Seconds()))
				return
			}
			p.nextPoll = time.Now().Add(p.interval)
			if err := s.invalidatePending(); err != nil {
				loginJSON(w, 503, "retry", 5)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			result, err := s.CLI.AuthLoginComplete(ctx)
			d, _ := result["data"].(map[string]any)
			if err == nil && d["status"] == "success" {
				s.login = nil
				http.SetCookie(w, &http.Cookie{Name: loginCookie, Value: "", Path: path, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
				loginJSON(w, 200, "success", 0)
				return
			}
			if !time.Now().Before(p.expires) {
				s.login = nil
				loginJSON(w, 410, "expired", 0)
				return
			}
			if err != nil {
				p.nextPoll = time.Now().Add(5 * time.Second)
				loginJSON(w, 200, "retry", 5)
				return
			}
			if d["status"] != "pending" {
				s.login = nil
				loginJSON(w, 410, "expired", 0)
				return
			}
			p.interval = loginInterval(d)
			p.nextPoll = time.Now().Add(p.interval)
			loginJSON(w, 200, "pending", int(p.interval.Seconds()))
			return
		}
		if r.Method == "POST" && !verified {
			if p.browser != "" {
				http.Error(w, "登录链接已在另一浏览器使用。", 409)
				return
			}
			if !userMode && !sameSecret(r.PostForm.Get("password"), s.OwnerPassword) {
				p.failures++
				if p.failures >= 5 {
					s.login = nil
					http.Error(w, "登录链接已锁定，请重新发起登录。", 410)
					return
				}
				renderLogin(w, 401, loginView{Error: "管理密码不正确。", CSRF: userCSRF, UserMode: userMode})
				return
			}
			if err := s.invalidatePending(); err != nil {
				http.Error(w, "无法安全启动登录，请重试。", 503)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			result, err := s.CLI.AuthLoginBegin(ctx)
			if err != nil {
				http.Error(w, "官方 CLI 发码失败，请重试或重新发起登录。", 502)
				return
			}
			d, _ := result["data"].(map[string]any)
			if d["status"] == "success" {
				s.login = nil
				renderLogin(w, 200, loginView{Success: true})
				return
			}
			if d["status"] != "pending" {
				http.Error(w, "官方 CLI 未返回待扫码状态。", 502)
				return
			}
			expiry, err := time.Parse(time.RFC3339Nano, fmt.Sprint(d["expires_at"]))
			if err != nil || !time.Now().Before(expiry) {
				s.login = nil
				http.Error(w, "二维码有效期无法验证，请重新发起登录。", 410)
				return
			}
			qrPath, _ := d["qr_image_path"].(string)
			img, err := readLoginQRImage(qrPath, s.CLI.AuthDir)
			if err != nil {
				http.Error(w, "二维码读取失败，请重新发起登录。", 502)
				return
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(img))
			if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
				http.Error(w, "二维码图片格式无效。", 502)
				return
			}
			browser, err := loginToken()
			if err != nil {
				http.Error(w, "Unable to start session", 500)
				return
			}
			nonce, err := loginToken()
			if err != nil {
				http.Error(w, "Unable to start session", 500)
				return
			}
			p.browser, p.nonce, p.image = browser, nonce, img
			if expiry.Before(p.expires) {
				p.expires = expiry
			}
			p.interval = loginInterval(d)
			p.nextPoll = time.Now().Add(p.interval)
			s.expireLogin(p)
			http.SetCookie(w, &http.Cookie{Name: loginCookie, Value: browser, Path: path, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: p.expires})
			http.Redirect(w, r, path, http.StatusSeeOther)
			return
		}
		if verified && len(p.image) > 0 {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'nonce-"+p.nonce+"'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
			renderLogin(w, 200, loginView{QR: template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(p.image)), Nonce: p.nonce, Expires: p.expires.Format(time.RFC3339), Interval: int(p.interval.Seconds()), CSRF: userCSRF, UserMode: userMode})
			return
		}
		if p.browser != "" {
			http.Error(w, "登录链接已在另一浏览器使用。", 409)
			return
		}
		renderLogin(w, 200, loginView{CSRF: userCSRF, UserMode: userMode})
	})
}
func loginInterval(d map[string]any) time.Duration {
	n, err := strconv.Atoi(fmt.Sprint(d["retry_after_seconds"]))
	if err != nil || n < 3 {
		n = 3
	}
	return time.Duration(n) * time.Second
}
func loginJSON(w http.ResponseWriter, code int, status string, retry int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "retry_after_seconds": retry})
}

type loginView struct {
	QR                    template.URL
	Nonce, Expires, Error string
	CSRF                  string
	Interval              int
	Success               bool
	UserMode              bool
}

func renderLogin(w http.ResponseWriter, code int, v loginView) {
	if webui.Render(w, code, "douyin-login", "", map[string]any{"QR": v.QR, "Expires": v.Expires, "Error": v.Error, "CSRF": v.CSRF, "Success": v.Success, "UserMode": v.UserMode}) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = loginPage.Execute(w, v)
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>抖音账号授权</title>
<style>body{margin:0;background:#10151e;color:#f0f4f8;font:16px system-ui,sans-serif;min-height:100vh;display:grid;place-items:center}main{box-sizing:border-box;width:min(440px,calc(100% - 32px));padding:28px;border:1px solid #344154;border-radius:18px;background:#192332}h1{font-size:24px;margin:0 0 14px}p{line-height:1.6;color:#b6c2d2}input,button{box-sizing:border-box;width:100%;padding:13px;border-radius:9px;font:inherit}input{background:#0d1520;color:white;border:1px solid #536277;margin:8px 0 14px}button{background:#67d49b;border:0;color:#10231a;font-weight:700;cursor:pointer}button:disabled{opacity:.65}img{display:block;width:min(100%,280px);height:auto;margin:20px auto;background:white;padding:8px;border-radius:8px}small{color:#9aaabf}a{color:#8ec8ff}.error{color:#ffb4ab}</style></head><body><main><h1>抖音账号授权</h1>
{{if .Success}}<p>当前账号已经登录。请返回 AI 客户端 查询账号状态。</p>
{{else if .QR}}<p>请使用抖音 App「扫一扫」扫描下方二维码，并在手机上确认授权。</p><p><small>官方 CLI 将申请默认权限（包括 AI 分身权限），MCP 提供已注册的分身能力，写入须另行批准。请先阅读<a href="https://lf3-cdn-tos.draftstatic.com/obj/ies-hotsoon-draft/microapp/86028a46-aa98-44d8-96eb-7b6add11cbe9.html" target="_blank" rel="noopener noreferrer">官方使用说明</a>。</small></p><img id="qr" src="{{.QR}}" alt="抖音登录二维码"><p id="status" role="status">等待扫码确认</p><button id="check">已扫码，开始检测</button><p><small id="expiry"></small></p>
<script nonce="{{.Nonce}}">
const button=document.getElementById('check'),status=document.getElementById('status'),qr=document.getElementById('qr'),expiry=document.getElementById('expiry');
const end=Date.parse({{.Expires}});let running=false,done=false;
function finish(msg){done=true;running=false;qr.remove();button.disabled=true;status.textContent=msg;}
function tick(){if(done)return;let left=Math.ceil((end-Date.now())/1000);expiry.textContent='二维码剩余 '+Math.max(0,left)+' 秒';if(left<=0&&!running){finish('二维码已过期，请返回 AI 客户端 重新发起登录。');}}
tick();setInterval(tick,1000);
const csrf={{.CSRF}};
async function poll(){if(done||!running)return;let delay=5;try{const res=await fetch(location.pathname+'/poll',{method:'POST',credentials:'same-origin',cache:'no-store',headers:{'X-CSRF-Token':csrf}});if(done)return;if(res.status===410){finish('登录链接已失效，请返回 AI 客户端 查询状态或重新登录。');return;}if(res.status===401||res.status===403){finish('浏览器授权已失效，请重新发起登录。');return;}const d=await res.json();if(done)return;if(d.status==='success'){finish('登录成功！请返回 AI 客户端 查询账号信息。');return;}delay=Math.max(3,d.retry_after_seconds||5);status.textContent=d.status==='retry'?'暂时无法确认，正在重试…':'等待抖音确认，正在自动检测…';}catch(e){if(done)return;status.textContent='网络暂时不可用，正在重试…';}if(Date.now()>=end){finish('二维码有效期已结束，请返回 AI 客户端 核对登录状态。');return;}if(!done)setTimeout(poll,delay*1000);}
button.addEventListener('click',()=>{if(running||done)return;running=true;button.disabled=true;status.textContent='正在检测登录状态…';poll();});window.addEventListener('pagehide',()=>{done=true;qr.remove();});
</script>
{{else}}<p>{{if .UserMode}}当前邮箱账号已登录。点击下方按钮获取官方抖音二维码。{{else}}请输入服务器管理密码，验证后才会获取官方抖音二维码。请勿在 AI 客户端 聊天中输入密码。{{end}}</p>{{if .Error}}<p class="error">{{.Error}}</p>{{end}}<form method="post" autocomplete="off">{{if .UserMode}}<input type="hidden" name="csrf" value="{{.CSRF}}">{{else}}<label for="password">管理密码</label><input id="password" name="password" type="password" required autocomplete="current-password">{{end}}<button type="submit">{{if .UserMode}}获取二维码{{else}}验证并获取二维码{{end}}</button></form><p><small>此链接为临时私人链接，仅供当前登录用户使用。</small></p>{{end}}</main></body></html>`))
