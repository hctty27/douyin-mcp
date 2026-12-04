package oauth

import (
	"encoding/json"
	"errors"
	"time"

	bolt "go.etcd.io/bbolt"
)

type ClientInfo struct {
	ID          string
	Name        string
	CreatedAt   time.Time
	Permissions []string
	LegacyAll   bool
	Revoked     bool
	RevokedAt   time.Time
	Active      bool
	TokenCount  int
}

var validPermissions = map[string]bool{
	"read": true, "write": true, "avatar": true, "maintenance": true,
}

// ClientForAccessToken resolves a bearer token to its client without returning
// or persisting the raw token. Revoked and expired credentials fail closed.
func (s *Server) ClientForAccessToken(token string) (ClientInfo, error) {
	var out ClientInfo
	if token == "" {
		return out, errors.New("missing bearer token")
	}
	raw, err := s.db.Get("access_tokens", []byte(hashToken(token)))
	if err != nil {
		return out, err
	}
	var tr tokenRecord
	if json.Unmarshal(raw, &tr) != nil || time.Now().After(tr.ExpiresAt) {
		return out, errors.New("expired access token")
	}
	var c client
	if err := getJSON(s.db, "oauth_clients", tr.ClientID, &c); err != nil || c.Revoked {
		return out, errors.New("client revoked or missing")
	}
	out = ClientInfo{
		ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt,
		Permissions: append([]string(nil), c.Permissions...),
		LegacyAll:   c.Permissions == nil, Revoked: c.Revoked,
		RevokedAt: c.RevokedAt, Active: true, TokenCount: 1,
	}
	return out, nil
}

// ListClients returns metadata only. OAuth secrets and bearer tokens are never exposed.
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
				ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt,
				Permissions: append([]string(nil), c.Permissions...),
				LegacyAll:   c.Permissions == nil, Revoked: c.Revoked,
				RevokedAt: c.RevokedAt, Active: active[c.ID] > 0 && !c.Revoked,
				TokenCount: active[c.ID],
			})
			return nil
		})
	})
	return out, err
}

// SetClientPermissions replaces the per-client tool groups. Read access is mandatory.
func (s *Server) SetClientPermissions(id string, permissions []string) error {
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
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("oauth_clients"))
		raw := b.Get([]byte(id))
		if raw == nil {
			return errors.New("client not found")
		}
		var c client
		if json.Unmarshal(raw, &c) != nil {
			return errors.New("invalid client record")
		}
		if c.Revoked {
			return errors.New("client is revoked")
		}
		c.Permissions = canonical
		updated, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return b.Put([]byte(id), updated)
	})
}

// RevokeClient atomically disables a client and removes all its credentials and pending grants.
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
					ClientID string `json:"client_id"`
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
