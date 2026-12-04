package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/hctty27/douyin-mcp/internal/testui"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestOAuthGrantsAndTokensAreIsolatedPerEmailUser(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	userManager := accounts.New(db, "https://mcp.example.com")
	alice, err := userManager.Register("alice@example.com", "correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := userManager.Register("bob@example.com", "another-correct-password")
	if err != nil {
		t.Fatal(err)
	}

	server := New(db, "https://mcp.example.com", strings.Repeat("owner-password-", 3))
	server.SetAccountManager(userManager)
	mux := http.NewServeMux()
	server.Register(mux)

	registerBody := `{"client_name":"Shared MCP client","redirect_uris":["https://client.example/callback"],"token_endpoint_auth_method":"none"}`
	registerReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(registerBody))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRec := httptest.NewRecorder()
	mux.ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("client registration failed: %d %s", registerRec.Code, registerRec.Body.String())
	}
	var clientResponse map[string]any
	if err := json.Unmarshal(registerRec.Body.Bytes(), &clientResponse); err != nil {
		t.Fatal(err)
	}
	clientID, _ := clientResponse["client_id"].(string)
	if clientID == "" {
		t.Fatal("client ID missing")
	}

	authorize := func(user accounts.User, state string) string {
		t.Helper()
		sessionRec := httptest.NewRecorder()
		if err := userManager.CreateSession(sessionRec, user.ID); err != nil {
			t.Fatal(err)
		}
		cookies := sessionRec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("user session cookie missing")
		}

		verifier := strings.Repeat("A", 43)
		sum := sha256.Sum256([]byte(verifier))
		challenge := base64.RawURLEncoding.EncodeToString(sum[:])
		query := url.Values{
			"client_id":             {clientID},
			"redirect_uri":          {"https://client.example/callback"},
			"response_type":         {"code"},
			"state":                 {state},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
			"scope":                 {"mcp"},
		}
		authReq := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil)
		authReq.AddCookie(cookies[0])
		authRec := httptest.NewRecorder()
		mux.ServeHTTP(authRec, authReq)
		if authRec.Code != http.StatusOK {
			t.Fatalf("authorize page for %s: %d %s", user.Email, authRec.Code, authRec.Body.String())
		}
		requestID := regexp.MustCompile(`name="request_id" value="([^"]+)"`).FindStringSubmatch(authRec.Body.String())
		if len(requestID) != 2 {
			if value := testui.Field(authRec.Body.String(), "RequestID"); value != "" {
				requestID = []string{"", value}
			}
		}
		csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(authRec.Body.String())
		if len(csrf) != 2 {
			if value := testui.Field(authRec.Body.String(), "CSRF"); value != "" {
				csrf = []string{"", value}
			}
		}
		userCSRF := regexp.MustCompile(`name="user_csrf" value="([^"]+)"`).FindStringSubmatch(authRec.Body.String())
		if len(userCSRF) != 2 {
			if value := testui.Field(authRec.Body.String(), "UserCSRF"); value != "" {
				userCSRF = []string{"", value}
			}
		}
		if len(requestID) != 2 || len(csrf) != 2 || len(userCSRF) != 2 {
			t.Fatalf("authorization page did not contain CSRF fields for %s", user.Email)
		}
		form := url.Values{
			"request_id": {requestID[1]},
			"csrf":       {csrf[1]},
			"user_csrf":  {userCSRF[1]},
			"decision":   {"approve"},
		}
		approveReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
		approveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		approveReq.Header.Set("Origin", "https://mcp.example.com")
		approveReq.AddCookie(cookies[0])
		approveRec := httptest.NewRecorder()
		mux.ServeHTTP(approveRec, approveReq)
		if approveRec.Code != http.StatusFound {
			t.Fatalf("authorization submit for %s: %d %s", user.Email, approveRec.Code, approveRec.Body.String())
		}
		location, err := url.Parse(approveRec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		code := location.Query().Get("code")
		if code == "" || location.Query().Get("state") != state {
			t.Fatalf("authorization redirect missing code or state for %s", user.Email)
		}

		tokenForm := url.Values{
			"grant_type":    {"authorization_code"},
			"client_id":     {clientID},
			"code":          {code},
			"redirect_uri":  {"https://client.example/callback"},
			"code_verifier": {verifier},
		}
		tokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokenForm.Encode()))
		tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		tokenRec := httptest.NewRecorder()
		mux.ServeHTTP(tokenRec, tokenReq)
		if tokenRec.Code != http.StatusOK {
			t.Fatalf("token exchange for %s: %d %s", user.Email, tokenRec.Code, tokenRec.Body.String())
		}
		var tokenResponse map[string]any
		if err := json.Unmarshal(tokenRec.Body.Bytes(), &tokenResponse); err != nil {
			t.Fatal(err)
		}
		access, _ := tokenResponse["access_token"].(string)
		if access == "" {
			t.Fatalf("access token missing for %s", user.Email)
		}
		info, err := server.ClientForAccessToken(access)
		if err != nil || info.UserID != user.ID || info.AccountID != user.ID {
			t.Fatalf("token identity mismatch for %s: info=%+v err=%v", user.Email, info, err)
		}
		if _, err := server.VerifyBearerToken(context.Background(), access, httptest.NewRequest(http.MethodPost, "/mcp", nil)); err != nil {
			t.Fatalf("bearer token rejected for %s: %v", user.Email, err)
		}
		return access
	}

	aliceToken := authorize(alice, "alice-state")
	bobToken := authorize(bob, "bob-state")

	if err := server.SetAccountPermissions(alice.ID, []string{"read", "write"}); err != nil {
		t.Fatal(err)
	}
	alicePolicy, err := server.GetAccountPolicy(alice.ID)
	if err != nil || len(alicePolicy.Permissions) != 2 {
		t.Fatalf("Alice's policy not saved: %+v %v", alicePolicy, err)
	}
	bobPolicy, err := server.GetAccountPolicy(bob.ID)
	if err != nil || len(bobPolicy.Permissions) != 1 || bobPolicy.Permissions[0] != "read" {
		t.Fatalf("Alice's permissions leaked to Bob: %+v %v", bobPolicy, err)
	}

	if err := server.RevokeClientForUser(alice.ID, clientID); err != nil {
		t.Fatal(err)
	}
	if _, err := server.ClientForAccessToken(aliceToken); err == nil {
		t.Fatal("revoked Alice token remained valid")
	}
	if info, err := server.ClientForAccessToken(bobToken); err != nil || info.UserID != bob.ID {
		t.Fatalf("revoking Alice's connection affected Bob: info=%+v err=%v", info, err)
	}

	alicePAT, aliceInfo, err := server.CreateAPITokenForUser(alice.ID, "Alice custom client", 30*24*60*60*1e9)
	if err != nil {
		t.Fatal(err)
	}
	bobPAT, bobInfo, err := server.CreateAPITokenForUser(bob.ID, "Bob custom client", 30*24*60*60*1e9)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := server.ClientForAccessToken(alicePAT); err != nil || info.UserID != alice.ID {
		t.Fatalf("Alice PAT identity mismatch: %+v %v", info, err)
	}
	if info, err := server.ClientForAccessToken(bobPAT); err != nil || info.UserID != bob.ID {
		t.Fatalf("Bob PAT identity mismatch: %+v %v", info, err)
	}
	if err := server.RevokeAPITokenForUser(bob.ID, aliceInfo.ID); err == nil {
		t.Fatal("Bob was able to revoke Alice's PAT")
	}
	if err := server.RevokeAPITokenForUser(alice.ID, aliceInfo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := server.ClientForAccessToken(alicePAT); err == nil {
		t.Fatal("revoked Alice PAT remained valid")
	}
	if _, err := server.ClientForAccessToken(bobPAT); err != nil {
		t.Fatalf("revoking Alice's PAT affected Bob: %v", err)
	}
	if bobInfo.UserID != bob.ID {
		t.Fatal("Bob PAT metadata is not user-scoped")
	}
}
