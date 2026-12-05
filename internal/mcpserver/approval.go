package mcpserver

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"github.com/hctty27/douyin-mcp/internal/webui"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

type approvalView struct {
	pendingWrite
	UserMode  bool
	UserEmail string
	CSRF      string
}

var approvalPage = template.Must(template.New("approve").Parse(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>抖音操作确认</title><body style="max-width:600px;margin:40px auto;padding:20px;font:16px system-ui;line-height:1.6"><h1>抖音操作确认</h1><p>操作类型：<strong>{{.Operation}}</strong></p><p>请仔细核对以下操作。不要把密码告诉 AI。</p><pre style="white-space:pre-wrap;overflow-wrap:anywhere;background:#eee;padding:16px">{{.Summary}}</pre><form method="post">{{if eq .Operation "avatar.agreement.confirm"}}<p><a href="{{index .Arguments "agreement_url"}}" target="_blank" rel="noopener noreferrer">阅读抖音官方法律协议</a></p><p><label><input type="checkbox" name="agreement_read" value="yes"> 我本人已阅读并明确同意该协议</label></p>{{end}}{{if .UserMode}}<p>当前账号：<strong>{{.UserEmail}}</strong></p><input type="hidden" name="csrf" value="{{.CSRF}}">{{else}}<label>管理密码 <input name="password" type="password" autocomplete="current-password" required></label>{{end}}<p><button name="decision" value="approve">确认此操作</button> <button name="decision" value="deny">拒绝此操作</button></p></form></body></html>`))

func (s *Server) ApprovalHandler() http.Handler {
	var mu sync.Mutex
	var failures int
	var blockedUntil time.Time
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.nativeOnly {
			http.Error(w, "Browser business approval disabled", http.StatusGone)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("Referrer-Policy", "strict-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		code := strings.TrimPrefix(r.URL.Path, "/approve/")
		if len(code) != 39 {
			http.NotFound(w, r)
			return
		}
		var p pendingWrite
		if getJSON(s.DB, "pending_writes", code, &p) != nil || p.Status != "pending" || time.Now().After(p.ExpiresAt) {
			http.Error(w, "Operation unavailable or expired.", 410)
			return
		}
		owner := p.UserID
		if owner == "" {
			owner = "owner"
		}
		currentUserID := s.UserID
		if currentUserID == "" {
			currentUserID = "owner"
		}
		if owner != currentUserID {
			http.NotFound(w, r)
			return
		}
		userMode := s.Accounts != nil && currentUserID != "owner"
		var userEmail, csrf string
		if userMode {
			user, err := s.Accounts.CurrentUser(r)
			if err != nil {
				if r.Method == http.MethodGet {
					http.Redirect(w, r, "/login?return_to="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
				} else {
					http.Error(w, "Login required", http.StatusUnauthorized)
				}
				return
			}
			if user.ID != currentUserID {
				http.Error(w, "This approval belongs to another user account", http.StatusForbidden)
				return
			}
			userEmail = user.Email
			csrf = s.Accounts.CSRFToken(r)
		}
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			agreementURL := ""
			if p.Operation == "avatar.agreement.confirm" {
				if raw, ok := p.Arguments["agreement_url"].(string); ok {
					if u, err := url.Parse(raw); err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
						agreementURL = raw
					}
				}
			}
			view := map[string]any{"Operation": p.Operation, "Summary": p.Summary, "UserMode": userMode, "UserEmail": userEmail, "CSRF": csrf, "AgreementURL": agreementURL}
			if webui.Render(w, 200, "approval", s.BaseURL, view) {
				return
			}
			_ = approvalPage.Execute(w, approvalView{pendingWrite: p, UserMode: userMode, UserEmail: userEmail, CSRF: csrf})
		case "POST":
			if r.Header.Get("Origin") != s.BaseURL {
				http.Error(w, "Invalid origin", 403)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 8192)
			if r.ParseForm() != nil {
				http.Error(w, "Invalid form", 400)
				return
			}
			if userMode {
				if !s.Accounts.ValidateCSRF(r, r.PostForm.Get("csrf")) {
					http.Error(w, "Invalid CSRF token", 403)
					return
				}
			} else {
				mu.Lock()
				if time.Now().Before(blockedUntil) {
					mu.Unlock()
					http.Error(w, "Too many attempts", 429)
					return
				}
				if len(s.OwnerPassword) < 24 || subtle.ConstantTimeCompare([]byte(r.Form.Get("password")), []byte(s.OwnerPassword)) != 1 {
					failures++
					if failures >= 5 {
						blockedUntil = time.Now().Add(5 * time.Minute)
						failures = 0
					}
					mu.Unlock()
					http.Error(w, "Invalid password", 403)
					return
				}
				failures = 0
				mu.Unlock()
			}
			decision := r.Form.Get("decision")
			if decision == "approve" && p.Operation == "avatar.agreement.confirm" && r.PostForm.Get("agreement_read") != "yes" {
				http.Error(w, "本人必须明确同意协议", 400)
				return
			}
			if decision != "approve" && decision != "deny" {
				http.Error(w, "Invalid decision", 400)
				return
			}
			err := s.DB.Update(func(tx *bolt.Tx) error {
				b := tx.Bucket([]byte("pending_writes"))
				if err := json.Unmarshal(b.Get([]byte(code)), &p); err != nil {
					return err
				}
				owner := p.UserID
				if owner == "" {
					owner = "owner"
				}
				if owner != currentUserID || p.Status != "pending" || time.Now().After(p.ExpiresAt) {
					return errors.New("expired, used or foreign operation")
				}
				p.Status = "approved"
				if decision == "deny" {
					p.Status = "denied"
				}
				raw, err := json.Marshal(p)
				if err != nil {
					return err
				}
				return b.Put([]byte(code), raw)
			})
			if err != nil {
				http.Error(w, "Approval no longer available", 409)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			if decision == "approve" {
				_, _ = w.Write([]byte("已确认。请返回 AI 客户端 继续执行。"))
			} else {
				_, _ = w.Write([]byte("已拒绝。该操作不会执行。"))
			}
		default:
			http.Error(w, "Method not allowed", 405)
		}
	})
}
