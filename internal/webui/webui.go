package webui

import (
	"embed"
	"encoding/json"
	"html/template"
	"net/http"
)

//go:embed web/*
var assets embed.FS

var shell = template.Must(template.New("shell").Parse(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Douyin MCP</title><link rel="stylesheet" href="/portal-assets/app.css"></head><body><div id="root" data-page="{{.Page}}" data-base="{{.Base}}" data-view="{{.View}}"></div><noscript>请启用 JavaScript。<a href="/">返回首页</a></noscript><script type="module" src="/portal-assets/app.js"></script></body></html>`))

func Available() bool {
	_, js := assets.ReadFile("web/app.js")
	_, css := assets.ReadFile("web/app.css")
	return js == nil && css == nil
}

// Render preserves the caller's existing cache, session, and anti-framing headers.
func Render(w http.ResponseWriter, status int, page, base string, view any) bool {
	if !Available() {
		return false
	}
	data, err := json.Marshal(view)
	if err != nil {
		return false
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = shell.Execute(w, struct{ Page, Base, View string }{page, base, string(data)})
	return true
}

func Asset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("asset")
	switch name {
	case "app.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case "app.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	default:
		http.NotFound(w, r)
		return
	}
	b, err := assets.ReadFile("web/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}
