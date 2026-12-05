package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hctty27/douyin-mcp/internal/webui"
	bolt "go.etcd.io/bbolt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/store"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

const (
	scopeMCP        = "mcp"
	codeLifetime    = 5 * time.Minute
	tokenLifetime   = 15 * time.Minute
	refreshLifetime = 90 * 24 * time.Hour
)

type Server struct {
	mu           sync.Mutex
	failures     int
	blockedUntil time.Time
	db           *store.Store
	issuer       string
	password     string
	accounts     *accounts.Manager
}

type client struct {
	ID           string    `json:"client_id"`
	Name         string    `json:"client_name"`
	RedirectURIs []string  `json:"redirect_uris"`
	AuthMethod   string    `json:"token_endpoint_auth_method"`
	SecretHash   string    `json:"secret_hash,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	Revoked      bool      `json:"revoked,omitempty"`
	RevokedAt    time.Time `json:"revoked_at,omitempty"`
}

type authRequest struct {
	UserID      string    `json:"user_id,omitempty"`
	ClientID    string    `json:"client_id"`
	ClientName  string    `json:"client_name"`
	RedirectURI string    `json:"redirect_uri"`
	State       string    `json:"state"`
	Challenge   string    `json:"code_challenge"`
	Scope       string    `json:"scope"`
	CSRF        string    `json:"csrf"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type authCode struct {
	ClientConfirmation bool      `json:"client_confirmation,omitempty"`
	UserID             string    `json:"user_id,omitempty"`
	ClientID           string    `json:"client_id"`
	RedirectURI        string    `json:"redirect_uri"`
	Challenge          string    `json:"code_challenge"`
	Scope              string    `json:"scope"`
	ExpiresAt          time.Time `json:"expires_at"`
}

type tokenRecord struct {
	ClientConfirmation bool      `json:"client_confirmation,omitempty"`
	ClientID           string    `json:"client_id"`
	UserID             string    `json:"user_id"`
	Scopes             []string  `json:"scopes"`
	ExpiresAt          time.Time `json:"expires_at"`
	AccountID          string    `json:"account_id,omitempty"`
}

func New(db *store.Store, issuer, ownerPassword string) *Server {
	return &Server{db: db, issuer: strings.TrimRight(issuer, "/"), password: strings.TrimSpace(ownerPassword)}
}

func (s *Server) SetAccountManager(manager *accounts.Manager) { s.accounts = manager }

func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.metadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.protectedResourceMetadata)
	mux.HandleFunc("GET /mcp/.well-known/oauth-protected-resource", s.protectedResourceMetadata)
	mux.HandleFunc("POST /oauth/register", s.registerClient)
	mux.HandleFunc("GET /oauth/authorize", s.authorizePage)
	mux.HandleFunc("POST /oauth/authorize", s.authorizeSubmit)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /oauth/revoke", s.revoke)
}

func (s *Server) VerifyBearerToken(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	key := []byte(hashToken(token))
	recordBytes, err := s.db.Get("access_tokens", key)
	if errors.Is(err, store.ErrNotFound) {
		raw, apiErr := s.db.Get("api_tokens", key)
		if apiErr != nil {
			return nil, fmt.Errorf("%w: bearer token not found", auth.ErrInvalidToken)
		}
		var api apiTokenRecord
		if json.Unmarshal(raw, &api) != nil || time.Now().After(api.ExpiresAt) {
			return nil, fmt.Errorf("%w: bearer token expired", auth.ErrInvalidToken)
		}
		userID := api.UserID
		if userID == "" {
			userID = "owner"
		}
		return &auth.TokenInfo{
			UserID: userID, Scopes: []string{scopeMCP}, Expiration: api.ExpiresAt,
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: token storage unavailable", auth.ErrInvalidToken)
	}
	var record tokenRecord
	if err := json.Unmarshal(recordBytes, &record); err != nil || time.Now().After(record.ExpiresAt) {
		_ = s.db.Delete("access_tokens", key)
		return nil, fmt.Errorf("%w: access token expired", auth.ErrInvalidToken)
	}
	var registered client
	if err := getJSON(s.db, "oauth_clients", record.ClientID, &registered); err != nil || registered.Revoked {
		_ = s.db.Delete("access_tokens", key)
		return nil, fmt.Errorf("%w: client authorization revoked", auth.ErrInvalidToken)
	}
	return &auth.TokenInfo{
		UserID: record.UserID, Scopes: record.Scopes, Expiration: record.ExpiresAt,
	}, nil
}

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	s.publicJSON(w)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer": s.issuer,
		"authorization_response_iss_parameter_supported": true,
		"authorization_endpoint":                         s.issuer + "/oauth/authorize",
		"token_endpoint":                                 s.issuer + "/oauth/token",
		"registration_endpoint":                          s.issuer + "/oauth/register",
		"revocation_endpoint":                            s.issuer + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_post", "client_secret_basic"},
		"scopes_supported":                               []string{scopeMCP},
	})
}

func (s *Server) protectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	s.publicJSON(w)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"resource":                 s.issuer + "/mcp",
		"authorization_servers":    []string{s.issuer},
		"scopes_supported":         []string{scopeMCP},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) publicJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Access-Control-Allow-Origin", "*")
}

func (s *Server) registerClient(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var input struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		Scope                   string   `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "invalid JSON client metadata")
		return
	}
	if len(input.RedirectURIs) == 0 || len(input.RedirectURIs) > 10 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "one to ten redirect_uris are required")
		return
	}
	for _, redirectURI := range input.RedirectURIs {
		if !validRedirectURI(redirectURI) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect URI must use HTTPS or a loopback HTTP callback")
			return
		}
	}
	method := input.TokenEndpointAuthMethod
	if method == "" {
		method = "none"
	}
	if method != "none" && method != "client_secret_post" && method != "client_secret_basic" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported token endpoint authentication method")
		return
	}
	id, err := randomToken(24)
	if err != nil {
		http.Error(w, "unable to register client", http.StatusInternalServerError)
		return
	}
	name := strings.Join(strings.Fields(strings.TrimSpace(input.ClientName)), " ")
	if name == "" {
		name = "MCP client"
	}
	if runes := []rune(name); len(runes) > 80 {
		name = string(runes[:80])
	}
	activeClients := 0
	_ = s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("oauth_clients")).ForEach(func(_, raw []byte) error {
			var existing client
			if json.Unmarshal(raw, &existing) == nil && !existing.Revoked {
				activeClients++
			}
			return nil
		})
	})
	if activeClients >= 100 {
		writeOAuthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "maximum active client registrations reached")
		return
	}
	record := client{
		ID: id, Name: name, RedirectURIs: input.RedirectURIs,
		AuthMethod: method, CreatedAt: time.Now().UTC(),
	}
	response := map[string]any{
		"client_id":                  id,
		"client_id_issued_at":        time.Now().Unix(),
		"client_name":                name,
		"redirect_uris":              input.RedirectURIs,
		"token_endpoint_auth_method": method,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"scope":                      scopeMCP,
	}
	if method != "none" {
		secret, genErr := randomToken(32)
		if genErr != nil {
			http.Error(w, "unable to register client", http.StatusInternalServerError)
			return
		}
		record.SecretHash = hashToken(secret)
		response["client_secret"] = secret
		response["client_secret_expires_at"] = 0
	}
	if err := putJSON(s.db, "oauth_clients", id, record); err != nil {
		http.Error(w, "unable to save client", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, response)
}

func (s *Server) authorizePage(w http.ResponseWriter, r *http.Request) {
	if s.accounts == nil && s.password == "" {
		http.Error(w, "owner authorization is not configured", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	if res := q.Get("resource"); res != "" && res != s.issuer+"/mcp" {
		writeOAuthError(w, 400, "invalid_target", "invalid resource")
		return
	}
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")
	state := q.Get("state")
	challenge := q.Get("code_challenge")
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		clientID == "" || redirectURI == "" || state == "" || challenge == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "authorization code with S256 PKCE is required")
		return
	}
	var registered client
	if err := getJSON(s.db, "oauth_clients", clientID, &registered); err != nil || registered.Revoked || !contains(registered.RedirectURIs, redirectURI) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client", "client or redirect URI is not registered")
		return
	}
	scope := q.Get("scope")
	if scope == "" {
		scope = scopeMCP
	}
	if scope != scopeMCP {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope", "only the mcp scope is supported")
		return
	}
	userID, userEmail, userCSRF := "owner", "", ""
	if s.accounts != nil {
		user, err := s.accounts.CurrentUser(r)
		if err != nil {
			returnTo := r.URL.RequestURI()
			http.Redirect(w, r, "/login?return_to="+url.QueryEscape(returnTo), http.StatusSeeOther)
			return
		}
		userID, userEmail = user.ID, user.Email
		userCSRF = s.accounts.CSRFToken(r)
	}
	requestID, err := randomToken(24)
	if err != nil {
		http.Error(w, "unable to start authorization", http.StatusInternalServerError)
		return
	}
	csrf, err := randomToken(24)
	if err != nil {
		http.Error(w, "unable to start authorization", http.StatusInternalServerError)
		return
	}
	request := authRequest{
		UserID: userID, ClientID: clientID, ClientName: registered.Name, RedirectURI: redirectURI,
		State: state, Challenge: challenge, Scope: scope, CSRF: csrf,
		ExpiresAt: time.Now().Add(10 * time.Minute),
	}
	if err := putJSON(s.db, "oauth_requests", requestID, request); err != nil {
		http.Error(w, "unable to start authorization", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	view := map[string]any{
		"RequestID": requestID, "CSRF": csrf, "UserCSRF": userCSRF,
		"UserEmail": userEmail, "LegacyOwner": s.accounts == nil,
		"ClientName": registered.Name, "Scope": scope, "Issuer": s.issuer, "RedirectURI": redirectURI,
	}
	if webui.Render(w, http.StatusOK, "oauth-consent", s.issuer, view) {
		return
	}
	_ = authorizeTemplate.Execute(w, view)
}

func (s *Server) authorizeSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != s.issuer {
		http.Error(w, "Invalid origin", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if s.accounts == nil && s.password == "" {
		http.Error(w, "owner authorization is not configured", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid form")
		return
	}
	requestID := r.FormValue("request_id")
	var request authRequest
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("oauth_requests"))
		if requestID == "" || json.Unmarshal(b.Get([]byte(requestID)), &request) != nil ||
			time.Now().After(request.ExpiresAt) || !constantTimeEqual(r.FormValue("csrf"), request.CSRF) {
			return errors.New("invalid authorization request")
		}
		return b.Delete([]byte(requestID))
	})
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "authorization request expired; restart the connection from your MCP client")
		return
	}
	if s.accounts != nil {
		user, userErr := s.accounts.CurrentUser(r)
		if userErr != nil || user.ID != request.UserID || !s.accounts.ValidateCSRF(r, r.FormValue("user_csrf")) {
			http.Error(w, "User session or CSRF validation failed", http.StatusForbidden)
			return
		}
	} else if request.UserID != "" && request.UserID != "owner" {
		http.Error(w, "Invalid authorization owner", http.StatusForbidden)
		return
	}
	if r.FormValue("decision") != "approve" {
		s.redirectError(w, request, "access_denied")
		return
	}
	if s.accounts == nil {
		s.mu.Lock()
		if time.Now().Before(s.blockedUntil) {
			s.mu.Unlock()
			http.Error(w, "Too many attempts", 429)
			return
		}
		if !constantTimeEqual(r.FormValue("password"), s.password) {
			s.failures++
			if s.failures >= 5 {
				s.blockedUntil = time.Now().Add(5 * time.Minute)
				s.failures = 0
			}
			s.mu.Unlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			_ = authorizeErrorTemplate.Execute(w, "Incorrect owner password. Return to your MCP client and retry authorization.")
			return
		}
		s.failures = 0
		s.mu.Unlock()
	}
	code, err := randomToken(32)
	if err != nil {
		http.Error(w, "unable to complete authorization", http.StatusInternalServerError)
		return
	}
	record := authCode{
		ClientConfirmation: r.FormValue("approval_model") == "client-v1",
		UserID:             request.UserID, ClientID: request.ClientID, RedirectURI: request.RedirectURI,
		Challenge: request.Challenge, Scope: request.Scope,
		ExpiresAt: time.Now().Add(codeLifetime),
	}
	codeRaw, err := json.Marshal(record)
	if err != nil {
		http.Error(w, "unable to complete authorization", http.StatusInternalServerError)
		return
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		if s.accounts != nil {
			key := []byte(request.UserID + ":" + request.ClientID)
			grant := clientAuthorization{UserID: request.UserID, ClientID: request.ClientID, CreatedAt: time.Now().UTC()}
			grantRaw, marshalErr := json.Marshal(grant)
			if marshalErr != nil {
				return marshalErr
			}
			if err := tx.Bucket([]byte("client_authorizations")).Put(key, grantRaw); err != nil {
				return err
			}
		}
		return tx.Bucket([]byte("oauth_codes")).Put([]byte(hashToken(code)), codeRaw)
	})
	if err != nil {
		http.Error(w, "unable to complete authorization", http.StatusInternalServerError)
		return
	}
	redirect, _ := url.Parse(request.RedirectURI)
	params := redirect.Query()
	params.Set("code", code)
	params.Set("state", request.State)
	params.Set("iss", s.issuer)
	redirect.RawQuery = params.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid form")
		return
	}
	if res := r.FormValue("resource"); res != "" && res != s.issuer+"/mcp" {
		writeOAuthError(w, 400, "invalid_target", "invalid resource")
		return
	}
	registered, err := s.authenticateClient(r)
	if err != nil {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}
	switch r.FormValue("grant_type") {
	case "authorization_code":
		s.exchangeCode(w, r, registered)
	case "refresh_token":
		s.refresh(w, r, registered)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant type is not supported")
	}
}

func (s *Server) authenticateClient(r *http.Request) (client, error) {
	id, secret, basic := "", "", false
	if username, password, ok := r.BasicAuth(); ok {
		id, secret, basic = username, password, true
	} else {
		id, secret = r.FormValue("client_id"), r.FormValue("client_secret")
	}
	var registered client
	if id == "" || getJSON(s.db, "oauth_clients", id, &registered) != nil || registered.Revoked {
		return registered, errors.New("unknown or revoked client")
	}
	switch registered.AuthMethod {
	case "none":
		if secret != "" {
			return registered, errors.New("public client must not send a secret")
		}
	case "client_secret_post":
		if basic || !constantTimeEqual(hashToken(secret), registered.SecretHash) {
			return registered, errors.New("invalid client secret")
		}
	case "client_secret_basic":
		if !basic || !constantTimeEqual(hashToken(secret), registered.SecretHash) {
			return registered, errors.New("invalid client secret")
		}
	default:
		return registered, errors.New("unsupported client authentication method")
	}
	return registered, nil
}

func (s *Server) exchangeCode(w http.ResponseWriter, r *http.Request, registered client) {
	code := r.FormValue("code")
	key := hashToken(code)
	var record authCode
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("oauth_codes"))
		if code == "" || json.Unmarshal(b.Get([]byte(key)), &record) != nil {
			return errors.New("invalid code")
		}
		if record.ClientID != registered.ID || record.RedirectURI != r.FormValue("redirect_uri") || time.Now().After(record.ExpiresAt) || !verifyPKCE(r.FormValue("code_verifier"), record.Challenge) {
			return errors.New("invalid grant")
		}
		return b.Delete([]byte(key))
	})
	if err != nil {
		writeOAuthError(w, 400, "invalid_grant", "authorization code, redirect URI or PKCE verifier is invalid")
		return
	}

	s.issueTokens(w, registered.ID, record.Scope, record.UserID, record.ClientConfirmation)
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request, registered client) {
	old := r.FormValue("refresh_token")
	oldKey := []byte(hashToken(old))
	access, err := randomToken(32)
	if err != nil {
		http.Error(w, "unable to issue token", 500)
		return
	}
	refresh, err := randomToken(48)
	if err != nil {
		http.Error(w, "unable to issue token", 500)
		return
	}
	now := time.Now().UTC()
	var record tokenRecord
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("refresh_tokens"))
		raw := b.Get(oldKey)
		if old == "" || raw == nil || json.Unmarshal(raw, &record) != nil ||
			record.ClientID != registered.ID || !now.Before(record.ExpiresAt) {
			return errors.New("invalid refresh")
		}
		if err := b.Delete(oldKey); err != nil {
			return err
		}
		refreshRecord := record
		refreshRecord.ExpiresAt = now.Add(refreshLifetime)
		refreshRaw, err := json.Marshal(refreshRecord)
		if err != nil {
			return err
		}
		if err := b.Put([]byte(hashToken(refresh)), refreshRaw); err != nil {
			return err
		}
		accessRecord := record
		accessRecord.ExpiresAt = now.Add(tokenLifetime)
		accessRaw, err := json.Marshal(accessRecord)
		if err != nil {
			return err
		}
		return tx.Bucket([]byte("access_tokens")).Put([]byte(hashToken(access)), accessRaw)
	})
	if err != nil {
		writeOAuthError(w, 400, "invalid_grant", "invalid or already-used refresh token")
		return
	}
	writeJSON(w, 200, map[string]any{
		"access_token": access, "token_type": "Bearer",
		"expires_in":    int(tokenLifetime.Seconds()),
		"refresh_token": refresh, "scope": strings.Join(record.Scopes, " "),
	})
}

func (s *Server) issueTokens(w http.ResponseWriter, clientID, scope, userID string, clientConfirmation bool) {
	access, err := randomToken(32)
	if err != nil {
		http.Error(w, "unable to issue token", http.StatusInternalServerError)
		return
	}
	refresh, err := randomToken(48)
	if err != nil {
		http.Error(w, "unable to issue token", http.StatusInternalServerError)
		return
	}
	now := time.Now().UTC()
	if userID == "" {
		userID = "owner"
	}
	accountID := userID
	if userID == "owner" {
		accountID = DefaultAccountID
	}
	accessRecord := tokenRecord{
		ClientConfirmation: clientConfirmation,
		ClientID:           clientID, UserID: userID, AccountID: accountID, Scopes: strings.Fields(scope),
		ExpiresAt: now.Add(tokenLifetime),
	}
	refreshRecord := tokenRecord{
		ClientConfirmation: clientConfirmation,
		ClientID:           clientID, UserID: userID, AccountID: accountID,
		Scopes: strings.Fields(scope), ExpiresAt: now.Add(refreshLifetime),
	}
	if err := putJSON(s.db, "access_tokens", hashToken(access), accessRecord); err != nil {
		http.Error(w, "unable to persist token", http.StatusInternalServerError)
		return
	}
	if err := putJSON(s.db, "refresh_tokens", hashToken(refresh), refreshRecord); err != nil {
		_ = s.db.Delete("access_tokens", []byte(hashToken(access)))
		http.Error(w, "unable to persist refresh token", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer",
		"expires_in":    int(tokenLifetime.Seconds()),
		"refresh_token": refresh, "scope": scope,
	})
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid form")
		return
	}
	registered, err := s.authenticateClient(r)
	if err != nil {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}
	token := r.FormValue("token")
	for _, bucket := range []string{"access_tokens", "refresh_tokens"} {
		key := hashToken(token)
		var record tokenRecord
		if getJSON(s.db, bucket, key, &record) == nil && record.ClientID == registered.ID {
			_ = s.db.Delete(bucket, []byte(key))
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) redirectError(w http.ResponseWriter, request authRequest, code string) {
	redirect, err := url.Parse(request.RedirectURI)
	if err != nil {
		http.Error(w, "invalid redirect URI", http.StatusBadRequest)
		return
	}
	params := redirect.Query()
	params.Set("error", code)
	params.Set("state", request.State)
	params.Set("iss", s.issuer)
	redirect.RawQuery = params.Encode()
	w.Header().Set("Location", redirect.String())
	w.WriteHeader(http.StatusFound)
}

func validRedirectURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.Hostname() == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return false
		}
		if port := u.Port(); port != "" {
			n, err := strconv.Atoi(port)
			if err != nil || n < 1 || n > 65535 {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func verifyPKCE(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return constantTimeEqual(base64.RawURLEncoding.EncodeToString(sum[:]), challenge)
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
	return hex.EncodeToString(sum[:])
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func putJSON(db *store.Store, bucket, key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return db.Put(bucket, []byte(key), data)
}

func getJSON(db *store.Store, bucket, key string, value any) error {
	data, err := db.Get(bucket, []byte(key))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

var authorizeTemplate = template.Must(template.New("authorize").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Authorize MCP connection</title>
<style>
:root{color-scheme:dark}*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;background:#10141c;color:#edf2f7;font:16px system-ui,sans-serif}
main{width:min(460px,calc(100% - 32px));padding:28px;border:1px solid #303b4c;border-radius:18px;background:#18212d}
h1{font-size:22px;margin:0 0 10px}p{color:#aab7c8;line-height:1.55}.scope{padding:12px;background:#111923;border-radius:10px;margin:18px 0;overflow-wrap:anywhere}
label{display:block;font-size:14px;margin:14px 0 6px}input{width:100%;padding:12px;border:1px solid #44536a;border-radius:9px;background:#0e151e;color:#fff}
button{width:100%;padding:12px;border:0;border-radius:9px;margin-top:12px;font-weight:650;cursor:pointer}.allow{background:#65d49a;color:#0b2417}.deny{background:#344153;color:#fff}
small{color:#8190a4}
</style></head><body><main>
<h1>连接 Douyin MCP</h1>
<p><strong>{{.ClientName}}</strong> 正在请求连接你的抖音账号。</p>
{{if .UserEmail}}<p>当前登录用户：<strong>{{.UserEmail}}</strong></p>{{end}}
<div class="scope"><strong>连接回调</strong><p>{{.RedirectURI}}</p><strong>协议范围</strong><p>{{.Scope}}</p><p>连接只作用于当前账号。请仅授权你信任、会在客户端确认每次写入的 AI；授权即委托该客户端管理操作审批，服务端无法独立验证每次点击。</p></div>
<form method="post" action="/oauth/authorize" autocomplete="off">
<input type="hidden" name="request_id" value="{{.RequestID}}"><input type="hidden" name="csrf" value="{{.CSRF}}">
{{if not .LegacyOwner}}<input type="hidden" name="user_csrf" value="{{.UserCSRF}}">{{else}}<label for="password">服务器管理密码</label><input id="password" type="password" name="password" required autocomplete="current-password">{{end}}
<input type="hidden" name="approval_model" value="client-v1"><button class="allow" type="submit" name="decision" value="approve">授权并信任客户端审批</button>
<button class="deny" type="submit" name="decision" value="deny" formnovalidate>取消</button>
</form><p><small>仅在你主动发起连接时授权。撤销连接不会影响其他客户端或账号权限。</small></p>
</main></body></html>`))
var authorizeErrorTemplate = template.Must(template.New("error").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Authorization failed</title><body style="font:16px system-ui;background:#10141c;color:#eee;padding:40px"><h2>Authorization not completed</h2><p>{{.}}</p></body></html>`))
