package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestOAuthAuthorizationCodePKCEFlow(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := New(db, "https://mcp.example.com", strings.Repeat("owner-password-", 3))
	mux := http.NewServeMux()
	server.Register(mux)

	registerBody := `{"client_name":"Gemini test","redirect_uris":["https://oauth-redirect.googleusercontent.com/r/test-client"],"token_endpoint_auth_method":"none"}`
	registerReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(registerBody))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	mux.ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", registerRec.Code, registerRec.Body.String())
	}
	var clientResponse map[string]any
	if err := json.Unmarshal(registerRec.Body.Bytes(), &clientResponse); err != nil {
		t.Fatal(err)
	}
	clientID, _ := clientResponse["client_id"].(string)
	if clientID == "" {
		t.Fatal("client_id missing")
	}

	verifier := strings.Repeat("A", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	query := url.Values{
		"client_id":             {clientID},
		"redirect_uri":          {"https://oauth-redirect.googleusercontent.com/r/test-client"},
		"response_type":         {"code"},
		"state":                 {"state-123"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"mcp"},
	}
	authReq := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil)
	authRec := httptest.NewRecorder()
	mux.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("authorize page: %d %s", authRec.Code, authRec.Body.String())
	}
	if authRec.Header().Get("Referrer-Policy") != "strict-origin" {
		t.Fatal("OAuth form referrer policy must preserve same-origin POST without leaking path")
	}
	requestID := regexp.MustCompile(`name="request_id" value="([^"]+)"`).FindStringSubmatch(authRec.Body.String())
	csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(authRec.Body.String())
	if len(requestID) != 2 || len(csrf) != 2 {
		t.Fatal("authorization form did not contain request id and CSRF token")
	}

	form := url.Values{
		"request_id": {requestID[1]},
		"csrf":       {csrf[1]},
		"password":   {strings.Repeat("owner-password-", 3)},
		"decision":   {"approve"},
	}
	for _, origin := range []string{"null", "https://evil.example", ""} {
		badReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
		badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		badReq.Header.Set("Origin", origin)
		badRec := httptest.NewRecorder()
		mux.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusForbidden {
			t.Fatalf("untrusted origin accepted: %q", origin)
		}
	}
	approveReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
	approveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	approveReq.Header.Set("Origin", "https://mcp.example.com")
	approveRec := httptest.NewRecorder()
	mux.ServeHTTP(approveRec, approveReq)
	if approveRec.Code != http.StatusFound {
		t.Fatalf("authorize submit: %d %s", approveRec.Code, approveRec.Body.String())
	}
	location, err := url.Parse(approveRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := location.Query().Get("code")
	if code == "" || location.Query().Get("state") != "state-123" {
		t.Fatal("authorization redirect missing code or state")
	}

	tokenForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {"https://oauth-redirect.googleusercontent.com/r/test-client"},
		"code_verifier": {verifier},
	}
	tokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokenForm.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenRec := httptest.NewRecorder()
	mux.ServeHTTP(tokenRec, tokenReq)
	if tokenRec.Code != http.StatusOK {
		t.Fatalf("token exchange: %d %s", tokenRec.Code, tokenRec.Body.String())
	}
	var tokenResponse map[string]any
	if err := json.Unmarshal(tokenRec.Body.Bytes(), &tokenResponse); err != nil {
		t.Fatal(err)
	}
	accessToken, _ := tokenResponse["access_token"].(string)
	refreshToken, _ := tokenResponse["refresh_token"].(string)
	if accessToken == "" || refreshToken == "" {
		t.Fatal("token response missing access or refresh token")
	}
	info, err := server.VerifyBearerToken(context.Background(), accessToken, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if err != nil || info.UserID != "owner" {
		t.Fatalf("access token verification failed: %v", err)
	}
}

func TestRedirectURIAndPKCEValidation(t *testing.T) {
	if !validRedirectURI("https://oauth-redirect.googleusercontent.com/r/test-client") {
		t.Fatal("Gemini OAuth redirect should be accepted")
	}
	if validRedirectURI("http://127.0.0.1:8765/callback") {
		t.Fatal("non-Gemini loopback redirect should be rejected")
	}
	if validRedirectURI("https://oauth.example.com/callback") {
		t.Fatal("unregistered non-Gemini HTTPS redirect should be rejected")
	}
	if validRedirectURI("https://oauth-redirect.googleusercontent.com/r/test-client#fragment") {
		t.Fatal("redirect with fragment should be rejected")
	}
	verifier := strings.Repeat("z", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !verifyPKCE(verifier, challenge) {
		t.Fatal("valid S256 verifier should pass")
	}
	if verifyPKCE(verifier, "invalid") {
		t.Fatal("invalid challenge should fail")
	}
}

func TestExpiredStateCleanup(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Put("oauth_codes", []byte("expired"), []byte(`{"expires_at":"2000-01-01T00:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	if err = db.CleanupExpired(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Get("oauth_codes", []byte("expired")); err == nil {
		t.Fatal("expired code retained")
	}
}
