package oauth

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/hctty27/douyin-mcp/internal/store"
	bolt "go.etcd.io/bbolt"
)

const DefaultAccountID = "douyin-primary"

type ClientInfo struct {
	ClientConfirmation bool
	ID                 string
	UserID             string
	Name               string
	AccountID          string
	AuthType           string
	CreatedAt          time.Time
	Active             bool
	Revoked            bool
	TokenCount         int
}

type AccountPolicy struct {
	AccountID   string    "json:\"account_id\""
	Permissions []string  "json:\"permissions\""
	UpdatedAt   time.Time "json:\"updated_at\""
}

type APITokenInfo struct {
	ID        string
	UserID    string
	Name      string
	AccountID string
	CreatedAt time.Time
	ExpiresAt time.Time
	Active    bool
}

type apiTokenRecord struct {
	ID        string    "json:\"id\""
	UserID    string    "json:\"user_id,omitempty\""
	Name      string    "json:\"name\""
	AccountID string    "json:\"account_id\""
	CreatedAt time.Time "json:\"created_at\""
	ExpiresAt time.Time "json:\"expires_at\""
}
type clientAuthorization struct {
	UserID    string    "json:\"user_id\""
	ClientID  string    "json:\"client_id\""
	CreatedAt time.Time "json:\"created_at\""
	Revoked   bool      "json:\"revoked,omitempty\""
	RevokedAt time.Time "json:\"revoked_at,omitempty\""
}

var validPermissions = map[string]bool{
	"read": true, "write": true, "avatar": true, "maintenance": true,
}

func normalizeAccountID(id string) string {
	if strings.TrimSpace(id) == "" {
		return DefaultAccountID
	}
	return strings.TrimSpace(id)
}

// GetAccountPolicy returns the single Douyin account's policy. A missing policy
// is deliberately read-only: business write permissions are never inherited
// from legacy per-client settings.
func (s *Server) GetAccountPolicy(accountID string) (AccountPolicy, error) {
	accountID = normalizeAccountID(accountID)
	var policy AccountPolicy
	err := getJSON(s.db, "account_policies", accountID, &policy)
	if errors.Is(err, store.ErrNotFound) {
		return AccountPolicy{AccountID: accountID, Permissions: []string{"read"}}, nil
	}
	if err != nil {
		return policy, err
	}
	if policy.Permissions == nil {
		policy.Permissions = []string{"read"}
	}
	policy.AccountID = accountID
	return policy, nil
}

// SetAccountPermissions changes the policy for the Douyin account itself.
// Every OAuth or bearer-token connection to this account uses the same policy.
func (s *Server) SetAccountPermissions(accountID string, permissions []string) error {
	accountID = normalizeAccountID(accountID)
	seen := map[string]bool{}
	for _, permission := range permissions {
		if !validPermissions[permission] {
			return errors.New("unknown permission")
		}
		seen[permission] = true
	}
	if !seen["read"] {
		return errors.New("read permission is mandatory")
	}
	canonical := []string{"read"}
	for _, permission := range []string{"write", "avatar", "maintenance"} {
		if seen[permission] {
			canonical = append(canonical, permission)
		}
	}
	policy := AccountPolicy{AccountID: accountID, Permissions: canonical, UpdatedAt: time.Now().UTC()}
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return s.db.Put("account_policies", []byte(accountID), raw)
}

// CreateAPIToken issues a one-time bearer credential for clients that support
// custom Authorization headers but do not implement OAuth discovery.
func (s *Server) CreateAPIToken(name string, lifetime time.Duration) (string, APITokenInfo, error) {
	return s.CreateAPITokenForUser("owner", name, lifetime)
}

func (s *Server) CreateAPITokenForUser(userID, name string, lifetime time.Duration) (string, APITokenInfo, error) {
	var info APITokenInfo
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", info, errors.New("user ID is required")
	}
	name = strings.Join(strings.Fields(strings.TrimSpace(name)), " ")
	if name == "" {
		return "", info, errors.New("token name is required")
	}
	if runes := []rune(name); len(runes) > 80 {
		name = string(runes[:80])
	}
	if lifetime < 24*time.Hour || lifetime > 365*24*time.Hour {
		return "", info, errors.New("token lifetime must be between 1 and 365 days")
	}
	token, err := randomToken(32)
	if err != nil {
		return "", info, err
	}
	id, err := randomToken(12)
	if err != nil {
		return "", info, err
	}
	now := time.Now().UTC()
	accountID := userID
	if userID == "owner" {
		accountID = DefaultAccountID
	}
	record := apiTokenRecord{
		ID: id, UserID: userID, Name: name, AccountID: accountID,
		CreatedAt: now, ExpiresAt: now.Add(lifetime),
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return "", info, err
	}
	if err := s.db.Put("api_tokens", []byte(hashToken(token)), raw); err != nil {
		return "", info, err
	}
	info = APITokenInfo{ID: id, UserID: userID, Name: name, AccountID: record.AccountID, CreatedAt: now, ExpiresAt: record.ExpiresAt, Active: true}
	return token, info, nil
}

// ListAPITokens never returns bearer secrets.
func (s *Server) ListAPITokens() ([]APITokenInfo, error) {
	var out []APITokenInfo
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("api_tokens")).ForEach(func(_, raw []byte) error {
			var record apiTokenRecord
			if err := json.Unmarshal(raw, &record); err != nil {
				return err
			}
			out = append(out, APITokenInfo{
				ID: record.ID, UserID: record.UserID, Name: record.Name, AccountID: normalizeAccountID(record.AccountID),
				CreatedAt: record.CreatedAt, ExpiresAt: record.ExpiresAt,
				Active: time.Now().Before(record.ExpiresAt),
			})
			return nil
		})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, err
}

// ListAPITokensForUser returns only the current user's static credentials.
func (s *Server) ListAPITokensForUser(userID string) ([]APITokenInfo, error) {
	all, err := s.ListAPITokens()
	if err != nil {
		return nil, err
	}
	out := make([]APITokenInfo, 0, len(all))
	for _, item := range all {
		owner := item.UserID
		if owner == "" {
			owner = "owner"
		}
		if owner == userID {
			out = append(out, item)
		}
	}
	return out, nil
}

// RevokeAPIToken immediately removes a static bearer credential.
func (s *Server) RevokeAPIToken(id string) error {
	found := false
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("api_tokens"))
		var keys [][]byte
		if err := b.ForEach(func(key, raw []byte) error {
			var record apiTokenRecord
			if json.Unmarshal(raw, &record) == nil && record.ID == id {
				keys = append(keys, append([]byte(nil), key...))
			}
			return nil
		}); err != nil {
			return err
		}
		for _, key := range keys {
			if err := b.Delete(key); err != nil {
				return err
			}
			found = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errors.New("API token not found")
	}
	return nil
}

// RevokeAPITokenForUser removes a static token only when it belongs to the caller.
func (s *Server) RevokeAPITokenForUser(userID, id string) error {
	found := false
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("api_tokens"))
		var keys [][]byte
		if err := b.ForEach(func(key, raw []byte) error {
			var record apiTokenRecord
			if json.Unmarshal(raw, &record) == nil && record.ID == id {
				owner := record.UserID
				if owner == "" {
					owner = "owner"
				}
				if owner == userID {
					keys = append(keys, append([]byte(nil), key...))
				}
			}
			return nil
		}); err != nil {
			return err
		}
		for _, key := range keys {
			if err := b.Delete(key); err != nil {
				return err
			}
			found = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errors.New("API token not found")
	}
	return nil
}

// ClientForAccessToken resolves OAuth and static bearer credentials to their
// connection identity and shared Douyin account. It never returns the secret.
func (s *Server) ClientForAccessToken(token string) (ClientInfo, error) {
	var out ClientInfo
	if token == "" {
		return out, errors.New("missing bearer token")
	}
	key := []byte(hashToken(token))
	raw, err := s.db.Get("access_tokens", key)
	if err == nil {
		var tr tokenRecord
		if json.Unmarshal(raw, &tr) != nil || time.Now().After(tr.ExpiresAt) {
			return out, errors.New("expired access token")
		}
		var c client
		if getJSON(s.db, "oauth_clients", tr.ClientID, &c) != nil || c.Revoked {
			return out, errors.New("client revoked or missing")
		}
		userID := tr.UserID
		if userID == "" {
			userID = "owner"
		}
		if userID != "owner" {
			var grant clientAuthorization
			if getJSON(s.db, "client_authorizations", userID+":"+c.ID, &grant) != nil || grant.Revoked {
				return out, errors.New("client authorization revoked or missing")
			}
		}
		accountID := tr.AccountID
		if accountID == "" {
			accountID = userID
			if userID == "owner" {
				accountID = DefaultAccountID
			}
		}
		return ClientInfo{
			ID: c.ID, UserID: userID, Name: c.Name, AccountID: normalizeAccountID(accountID),
			AuthType: "oauth", CreatedAt: c.CreatedAt, Active: true, ClientConfirmation: tr.ClientConfirmation,
		}, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return out, err
	}
	raw, err = s.db.Get("api_tokens", key)
	if err != nil {
		return out, err
	}
	var record apiTokenRecord
	if json.Unmarshal(raw, &record) != nil || time.Now().After(record.ExpiresAt) {
		return out, errors.New("expired or invalid bearer token")
	}
	userID := record.UserID
	if userID == "" {
		userID = "owner"
	}
	accountID := record.AccountID
	if accountID == "" {
		accountID = userID
		if userID == "owner" {
			accountID = DefaultAccountID
		}
	}
	return ClientInfo{
		ID: "pat:" + record.ID, UserID: userID, Name: record.Name,
		AccountID: normalizeAccountID(accountID), AuthType: "bearer",
		CreatedAt: record.CreatedAt, Active: true,
	}, nil
}

// ListClients returns OAuth connection metadata only; no client receives its
// own business permission policy.
// ListClientsForUser exposes only OAuth grants owned by one email account.
func (s *Server) ListClientsForUser(userID string) ([]ClientInfo, error) {
	grants := make(map[string]clientAuthorization)
	if err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("client_authorizations")).ForEach(func(_, raw []byte) error {
			var grant clientAuthorization
			if err := json.Unmarshal(raw, &grant); err != nil {
				return err
			}
			if grant.UserID == userID {
				grants[grant.ClientID] = grant
			}
			return nil
		})
	}); err != nil {
		return nil, err
	}
	active := make(map[string]int)
	if err := s.db.View(func(tx *bolt.Tx) error {
		for _, bucketName := range []string{"access_tokens", "refresh_tokens"} {
			if err := tx.Bucket([]byte(bucketName)).ForEach(func(_, raw []byte) error {
				var tr tokenRecord
				if json.Unmarshal(raw, &tr) == nil && tr.UserID == userID && time.Now().Before(tr.ExpiresAt) {
					active[tr.ClientID]++
				}
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var out []ClientInfo
	for clientID, grant := range grants {
		var c client
		if getJSON(s.db, "oauth_clients", clientID, &c) != nil {
			continue
		}
		out = append(out, ClientInfo{
			ID: c.ID, UserID: userID, Name: c.Name, AccountID: userID, AuthType: "oauth",
			CreatedAt: c.CreatedAt, Revoked: grant.Revoked || c.Revoked,
			Active: active[c.ID] > 0 && !grant.Revoked && !c.Revoked, TokenCount: active[c.ID],
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// RevokeClientForUser revokes only this user's authorization and tokens.
func (s *Server) RevokeClientForUser(userID, id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		key := []byte(userID + ":" + id)
		b := tx.Bucket([]byte("client_authorizations"))
		raw := b.Get(key)
		if raw == nil {
			return errors.New("client authorization not found")
		}
		var grant clientAuthorization
		if json.Unmarshal(raw, &grant) != nil || grant.UserID != userID || grant.ClientID != id {
			return errors.New("invalid client authorization")
		}
		grant.Revoked = true
		grant.RevokedAt = time.Now().UTC()
		updated, err := json.Marshal(grant)
		if err != nil {
			return err
		}
		if err := b.Put(key, updated); err != nil {
			return err
		}
		for _, name := range []string{"access_tokens", "refresh_tokens", "oauth_codes", "oauth_requests"} {
			bucket := tx.Bucket([]byte(name))
			var keys [][]byte
			if err := bucket.ForEach(func(k, value []byte) error {
				var candidate struct {
					ClientID string "json:\"client_id\""
					UserID   string "json:\"user_id\""
				}
				if json.Unmarshal(value, &candidate) == nil && candidate.ClientID == id && candidate.UserID == userID {
					keys = append(keys, append([]byte(nil), k...))
				}
				return nil
			}); err != nil {
				return err
			}
			for _, k := range keys {
				if err := bucket.Delete(k); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Server) ListClients() ([]ClientInfo, error) {
	var out []ClientInfo
	err := s.db.View(func(tx *bolt.Tx) error {
		active := map[string]int{}
		for _, name := range []string{"access_tokens", "refresh_tokens"} {
			if err := tx.Bucket([]byte(name)).ForEach(func(_, raw []byte) error {
				var tr tokenRecord
				if json.Unmarshal(raw, &tr) == nil && time.Now().Before(tr.ExpiresAt) {
					active[tr.ClientID]++
				}
				return nil
			}); err != nil {
				return err
			}
		}
		return tx.Bucket([]byte("oauth_clients")).ForEach(func(_, raw []byte) error {
			var c client
			if err := json.Unmarshal(raw, &c); err != nil {
				return err
			}
			out = append(out, ClientInfo{
				ID: c.ID, Name: c.Name, AccountID: DefaultAccountID, AuthType: "oauth",
				CreatedAt: c.CreatedAt, Revoked: c.Revoked,
				Active: active[c.ID] > 0 && !c.Revoked, TokenCount: active[c.ID],
			})
			return nil
		})
	})
	return out, err
}

// RevokeClient disables an OAuth connection and removes all its credentials
// and pending authorization grants. It does not change the account policy.
func (s *Server) RevokeClient(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		clients := tx.Bucket([]byte("oauth_clients"))
		raw := clients.Get([]byte(id))
		if raw == nil {
			return errors.New("client not found")
		}
		var c client
		if json.Unmarshal(raw, &c) != nil {
			return errors.New("invalid client record")
		}
		c.Revoked = true
		c.RevokedAt = time.Now().UTC()
		updated, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err := clients.Put([]byte(id), updated); err != nil {
			return err
		}
		for _, name := range []string{"access_tokens", "refresh_tokens", "oauth_codes", "oauth_requests"} {
			b := tx.Bucket([]byte(name))
			var keys [][]byte
			if err := b.ForEach(func(key, value []byte) error {
				var candidate struct {
					ClientID string "json:\"client_id\""
				}
				if json.Unmarshal(value, &candidate) == nil && candidate.ClientID == id {
					keys = append(keys, append([]byte(nil), key...))
				}
				return nil
			}); err != nil {
				return err
			}
			for _, key := range keys {
				if err := b.Delete(key); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
