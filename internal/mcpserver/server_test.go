package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/cli"
	"github.com/hctty27/douyin-mcp/internal/store"
	"github.com/hctty27/douyin-mcp/internal/upload"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPStreamableHTTPListsExpectedTools(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	uploads, err := upload.New(db, t.TempDir(), "https://mcp.example.com")
	if err != nil {
		t.Fatal(err)
	}

	server := New(&cli.Runner{Binary: "/bin/true", AuthDir: t.TempDir(), Home: t.TempDir()}, db, uploads, "https://mcp.example.com", "owner-password-test").Build()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})

	initialize := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "mcp-smoke-test", "version": "1.0"},
		},
	}
	initializeResponse := postMCP(t, handler, initialize)
	if initializeResponse["error"] != nil {
		t.Fatalf("initialize error: %#v", initializeResponse["error"])
	}

	notification := map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}
	reqBody, _ := json.Marshal(notification)
	notificationReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(reqBody))
	notificationReq.Header.Set("Content-Type", "application/json")
	notificationReq.Header.Set("Accept", "application/json, text/event-stream")
	notificationReq.Header.Set("MCP-Protocol-Version", "2025-11-25")
	notificationRec := httptest.NewRecorder()
	handler.ServeHTTP(notificationRec, notificationReq)
	if notificationRec.Code < 200 || notificationRec.Code >= 300 {
		t.Fatalf("initialized notification status: %d %s", notificationRec.Code, notificationRec.Body.String())
	}

	listResponse := postMCP(t, handler, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}})
	if listResponse["error"] != nil {
		t.Fatalf("tools/list error: %#v", listResponse["error"])
	}
	result, _ := listResponse["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if len(tools) != 40 {
		t.Fatalf("expected 40 tools, got %d", len(tools))
	}
	names := map[string]bool{}
	for _, item := range tools {
		if tool, ok := item.(map[string]any); ok {
			if name, ok := tool["name"].(string); ok {
				names[name] = true
			}
		}
	}
	for _, item := range tools {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := tool["name"].(string)
		if name == "execute_command" || name == "run_shell" || name == "douyin_cli" || name == "douyin_self_update_check" || name == "douyin_prepare_cli_update" {
			t.Errorf("generic command execution tool must never be exposed: %q", name)
		}
	}
	for _, expected := range []string{
		"douyin_auth_status", "douyin_user_profile", "douyin_video_list",
		"douyin_search_all", "douyin_search_vision", "douyin_comment_list",
		"douyin_history_search", "douyin_create_video_upload_link",
		"douyin_prepare_write", "douyin_confirm_write",
		"douyin_avatar_biz_list", "douyin_avatar_profile_get", "douyin_avatar_voice_config", "douyin_avatar_voice_query", "douyin_high_code_avatar_get", "douyin_high_code_avatar_publish_status", "douyin_prepare_avatar_write", "douyin_create_audio_upload_link", "douyin_create_zip_upload_link",
	} {
		if !names[expected] {
			t.Errorf("missing MCP tool %q", expected)
		}
	}
}

func postMCP(t *testing.T, handler http.Handler, payload map[string]any) map[string]any {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code < 200 || rec.Code >= 300 {
		t.Fatalf("MCP HTTP status %d: %s", rec.Code, rec.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid MCP JSON response: %v: %s", err, rec.Body.String())
	}
	return response
}

func TestReadLoginQRImage(t *testing.T) {
	authDir := t.TempDir()
	authFile := filepath.Join(authDir, "qr.png")
	if err := os.WriteFile(authFile, []byte("png"), 0600); err != nil {
		t.Fatal(err)
	}
	if b, err := readLoginQRImage(authFile, authDir); err != nil || string(b) != "png" {
		t.Fatalf("auth-dir QR rejected: %q %v", b, err)
	}
	f, err := os.CreateTemp(os.TempDir(), "douyin-login-test-*.png")
	if err != nil {
		t.Fatal(err)
	}
	tempFile := f.Name()
	if _, err := f.Write([]byte("png")); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tempFile)
	if b, err := readLoginQRImage(tempFile, authDir); err != nil || string(b) != "png" {
		t.Fatalf("official CLI temp QR rejected: %q %v", b, err)
	}
	other, err := os.CreateTemp(os.TempDir(), "other-qr-*.png")
	if err != nil {
		t.Fatal(err)
	}
	otherPath := other.Name()
	_, _ = other.Write([]byte("png"))
	_ = other.Close()
	defer os.Remove(otherPath)
	if _, err := readLoginQRImage(otherPath, authDir); err == nil {
		t.Fatal("arbitrary temp path accepted")
	}
	link := filepath.Join(authDir, "link.png")
	if err := os.Symlink(authFile, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readLoginQRImage(link, authDir); err == nil {
		t.Fatal("QR symlink accepted")
	}
}

func TestPrivateWebLogin(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	authDir := filepath.Join(dir, "auth")
	binary := filepath.Join(dir, "fake-cli")
	marker := filepath.Join(dir, "begin")
	expiry := time.Now().Add(2 * time.Minute).Format(time.RFC3339)
	script := "#!/bin/sh\n" +
		"if [ \"$2\" = status ]; then echo '{\"ok\":true,\"data\":{\"logged_in\":false}}'; exit 0; fi\n" +
		"if [ \"$3\" = --begin ]; then touch '" + marker + "'; echo 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jf2kAAAAASUVORK5CYII=' | base64 -d > \"$DOUYIN_OPEN_CLI_AUTH_DIR/qr.png\"; echo '{\"ok\":true,\"data\":{\"status\":\"pending\",\"qr_image_path\":\"qr.png\",\"expires_at\":\"" + expiry + "\",\"retry_after_seconds\":1}}'; exit 0; fi\n" +
		"if [ \"$3\" = --complete ]; then echo '{\"ok\":true,\"data\":{\"status\":\"success\"}}'; exit 0; fi\nexit 2\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	uploads, err := upload.New(db, filepath.Join(dir, "uploads"), "https://mcp.example.com")
	if err != nil {
		t.Fatal(err)
	}
	app := New(&cli.Runner{Binary: binary, AuthDir: authDir, Home: home}, db, uploads, "https://mcp.example.com", "owner-password-test")
	mcpServer := app.Build()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	init := postMCP(t, handler, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "web-login-test", "version": "1"}}})
	if init["error"] != nil {
		t.Fatalf("initialize failed")
	}
	call := postMCP(t, handler, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "douyin_auth_login_begin", "arguments": map[string]any{}}})
	result := call["result"].(map[string]any)
	structured := result["structuredContent"].(map[string]any)
	link := structured["login_url"].(string)
	path := strings.TrimPrefix(link, app.BaseURL)
	if !strings.HasPrefix(path, "/login/") {
		t.Fatal("missing private link")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("CLI started before owner password")
	}
	request := func(method, path, body, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		app.LoginHandler().ServeHTTP(rec, req)
		return rec
	}
	get := request("GET", path, "", "", nil)
	if get.Code != 200 || strings.Contains(get.Body.String(), "data:image/png") || !strings.Contains(get.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("unauthorized page exposed QR or cached")
	}
	if request("POST", path, "password=wrong", app.BaseURL, nil).Code != 401 {
		t.Fatal("wrong password accepted")
	}
	if request("POST", path, "password=owner-password-test", "https://evil.example", nil).Code != 403 {
		t.Fatal("cross-origin request accepted")
	}
	if request("POST", path+"/poll", "", app.BaseURL, nil).Code != 401 {
		t.Fatal("unverified polling accepted")
	}
	post := request("POST", path, "password=owner-password-test", app.BaseURL, nil)
	if post.Code != 303 {
		t.Fatalf("password verified but QR failed: %d %s", post.Code, post.Body.String())
	}
	cookie := post.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("insecure browser cookie")
	}
	if request("GET", path, "", "", nil).Code != 409 {
		t.Fatal("second browser saw QR")
	}
	qr := request("GET", path, "", "", cookie)
	if qr.Code != 200 || !strings.Contains(qr.Body.String(), "data:image/png;base64,") || (!strings.Contains(qr.Body.String(), "已扫码，开始检测") && !strings.Contains(qr.Body.String(), `data-page="douyin-login"`)) || strings.Contains(qr.Body.String(), "ZgotmplZ") {
		t.Fatal("QR page rendering failed")
	}
	if request("POST", path+"/poll", "", app.BaseURL, cookie).Code != 429 {
		t.Fatal("poll interval not enforced")
	}
	app.accountMu.Lock()
	app.login.nextPoll = time.Now().Add(-time.Second)
	app.accountMu.Unlock()
	poll := request("POST", path+"/poll", "", app.BaseURL, cookie)
	if poll.Code != 200 || !strings.Contains(poll.Body.String(), "success") {
		t.Fatal("mock login not completed")
	}
	if request("GET", path, "", "", cookie).Code != 410 {
		t.Fatal("completed link replay accepted")
	}
	_, st, err := app.authLoginBegin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	expPath := strings.TrimPrefix(st["login_url"].(string), app.BaseURL)
	app.accountMu.Lock()
	app.login.expires = time.Now().Add(-time.Second)
	app.accountMu.Unlock()
	if request("GET", expPath, "", "", nil).Code != 410 {
		t.Fatal("expired link accepted")
	}
}
