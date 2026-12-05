package mcpserver

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/hctty27/douyin-mcp/internal/testui"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	bolt "go.etcd.io/bbolt"
)

func issueAuditTestToken(t *testing.T, app *Server, delegated ...bool) (*oauth.Server, string, string) {
	t.Helper()
	authServer := oauth.New(app.DB, app.BaseURL, app.OwnerPassword)
	mux := http.NewServeMux()
	authServer.Register(mux)
	registerBody := "{\"client_name\":\"Audit test client\",\"redirect_uris\":[\"https://oauth-redirect.googleusercontent.com/r/audit-test\"],\"token_endpoint_auth_method\":\"none\"}"
	registerReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(registerBody))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	mux.ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register client: %d %s", registerRec.Code, registerRec.Body.String())
	}
	var registered map[string]any
	if err := json.Unmarshal(registerRec.Body.Bytes(), &registered); err != nil {
		t.Fatal(err)
	}
	clientID, _ := registered["client_id"].(string)
	verifier := strings.Repeat("V", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	query := url.Values{"client_id": {clientID}, "redirect_uri": {"https://oauth-redirect.googleusercontent.com/r/audit-test"}, "response_type": {"code"}, "state": {"audit-state"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"mcp"}}
	authReq := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil)
	authRec := httptest.NewRecorder()
	mux.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("authorize: %d %s", authRec.Code, authRec.Body.String())
	}
	requestID := regexp.MustCompile("name=\"request_id\" value=\"([^\"]+)\"").FindStringSubmatch(authRec.Body.String())
	if len(requestID) != 2 {
		if value := testui.Field(authRec.Body.String(), "RequestID"); value != "" {
			requestID = []string{"", value}
		}
	}
	csrf := regexp.MustCompile("name=\"csrf\" value=\"([^\"]+)\"").FindStringSubmatch(authRec.Body.String())
	if len(csrf) != 2 {
		if value := testui.Field(authRec.Body.String(), "CSRF"); value != "" {
			csrf = []string{"", value}
		}
	}
	if len(requestID) != 2 || len(csrf) != 2 {
		t.Fatal("OAuth form fields missing")
	}
	form := url.Values{"request_id": {requestID[1]}, "csrf": {csrf[1]}, "password": {app.OwnerPassword}, "decision": {"approve"}}
	if len(delegated) > 0 && delegated[0] {
		form.Set("approval_model", "client-v1")
	}
	approveReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
	approveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	approveReq.Header.Set("Origin", app.BaseURL)
	approveRec := httptest.NewRecorder()
	mux.ServeHTTP(approveRec, approveReq)
	if approveRec.Code != http.StatusFound {
		t.Fatalf("approve: %d %s", approveRec.Code, approveRec.Body.String())
	}
	redirect, _ := url.Parse(approveRec.Header().Get("Location"))
	code := redirect.Query().Get("code")
	tokenForm := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code}, "redirect_uri": {"https://oauth-redirect.googleusercontent.com/r/audit-test"}, "code_verifier": {verifier}}
	tokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokenForm.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenRec := httptest.NewRecorder()
	mux.ServeHTTP(tokenRec, tokenReq)
	if tokenRec.Code != http.StatusOK {
		t.Fatalf("token: %d %s", tokenRec.Code, tokenRec.Body.String())
	}
	var tokenResponse map[string]any
	if err := json.Unmarshal(tokenRec.Body.Bytes(), &tokenResponse); err != nil {
		t.Fatal(err)
	}
	access, _ := tokenResponse["access_token"].(string)
	return authServer, clientID, access
}

func TestAccountScopedToolPermissionsAndAuditRedaction(t *testing.T) {
	app, _ := newAvatarTest(t)
	authServer, _, firstAccess := issueAuditTestToken(t, app)
	_, _, secondAccess := issueAuditTestToken(t, app)
	called := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"isError\":false}}"))
	})
	handler := app.AuditHandler(authServer, next)
	call := func(token, tool string) *httptest.ResponseRecorder {
		body := fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":%q,\"arguments\":{\"text\":\"private-content\"}}}", tool)
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(firstAccess, "douyin_user_profile"); w.Code != 200 {
		t.Fatalf("read tool rejected: %d %s", w.Code, w.Body.String())
	}
	if w := call(firstAccess, "douyin_prepare_write"); w.Code != http.StatusForbidden || called != 1 {
		t.Fatalf("write should be denied by default: status=%d called=%d body=%s", w.Code, called, w.Body.String())
	}
	if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	if w := call(firstAccess, "douyin_prepare_write"); w.Code != 200 || called != 2 {
		t.Fatalf("account-granted write tool rejected: %d %d", w.Code, called)
	}
	if w := call(secondAccess, "douyin_prepare_write"); w.Code != 200 || called != 3 {
		t.Fatalf("second client did not inherit the same account policy: %d %d", w.Code, called)
	}
	pat, _, err := authServer.CreateAPIToken("QwenWork", 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if w := call(pat, "douyin_prepare_write"); w.Code != 200 || called != 4 {
		t.Fatalf("static bearer client did not inherit the account policy: %d %d", w.Code, called)
	}
	if requiredToolPermission("douyin_prepare_avatar_write") != "avatar" ||
		requiredToolPermission("douyin_prepare_cli_update") != "unknown" ||
		requiredToolPermission("douyin_self_update_check") != "unknown" ||
		operationPermission("self.update") != "unknown" ||
		requiredToolPermission("douyin_create_audio_upload_link") != "avatar" ||
		requiredToolPermission("future_unclassified_tool") != "unknown" {
		t.Fatal("special or unknown tool groups classified incorrectly")
	}
	var auditJSON []byte
	count := 0
	if err := app.DB.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("audit_events")).ForEach(func(_, raw []byte) error {
			count++
			auditJSON = append(auditJSON, raw...)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if count != 5 {
		t.Fatalf("expected 5 audit events, got %d", count)
	}
	if strings.Contains(string(auditJSON), "private-content") || strings.Contains(string(auditJSON), firstAccess) || strings.Contains(string(auditJSON), pat) {
		t.Fatal("audit log stored sensitive request content or bearer token")
	}
	if !strings.Contains(string(auditJSON), "\"outcome\":\"denied\"") ||
		!strings.Contains(string(auditJSON), "\"account_id\":\""+oauth.DefaultAccountID+"\"") ||
		!strings.Contains(string(auditJSON), "\"client_name\":\"QwenWork\"") {
		t.Fatal("audit log missing account, denied tool, or static-token client identity")
	}
}

func TestConfirmationUsesActualOperationPermission(t *testing.T) {
	app, _ := newAvatarTest(t)
	authServer, _, access := issueAuditTestToken(t, app)
	called := 0
	handler := app.AuditHandler(authServer, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))
	for _, tc := range []struct {
		operation  string
		permission string
	}{
		{"comment.create", "write"},
		{"avatar.profile.update", "avatar"},
	} {
		code, err := confirmationCode()
		if err != nil {
			t.Fatal(err)
		}
		if err := savePending(app.DB, code, pendingWrite{Code: code, Operation: tc.operation, Status: "approved", ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		call := func() int {
			body := fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"douyin_confirm_write\",\"arguments\":{\"confirmation_code\":%q}}}", code)
			r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
			r.Header.Set("Authorization", "bearer "+access)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			return w.Code
		}
		if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read"}); err != nil {
			t.Fatal(err)
		}
		if status := call(); status != http.StatusForbidden {
			t.Fatalf("disabled %s operation passed: %d", tc.operation, status)
		}
		if err := authServer.SetAccountPermissions(oauth.DefaultAccountID, []string{"read", tc.permission}); err != nil {
			t.Fatal(err)
		}
		if status := call(); status != http.StatusOK {
			t.Fatalf("enabled %s operation rejected: %d", tc.operation, status)
		}
	}
	if called != 2 {
		t.Fatalf("unexpected dispatch count: %d", called)
	}
}
