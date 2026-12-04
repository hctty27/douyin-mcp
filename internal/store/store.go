package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

var ErrNotFound = errors.New("record not found")

type Store struct {
	db *bolt.DB
}

var buckets = [][]byte{
	[]byte("oauth_clients"),
	[]byte("oauth_requests"),
	[]byte("oauth_codes"),
	[]byte("access_tokens"),
	[]byte("refresh_tokens"),
	[]byte("pending_writes"),
	[]byte("upload_tickets"),
	[]byte("audit_events"),
	[]byte("account_policies"),
	[]byte("api_tokens"),
	[]byte("users"),
	[]byte("user_emails"),
	[]byte("user_sessions"),
	[]byte("client_authorizations"),
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: 2 * time.Second, NoFreelistSync: false})
	if err != nil {
		return nil, err
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		for _, name := range buckets {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Get(bucket string, key []byte) ([]byte, error) {
	var value []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucket))
		if b == nil {
			return ErrNotFound
		}
		v := b.Get(key)
		if v == nil {
			return ErrNotFound
		}
		value = append([]byte(nil), v...)
		return nil
	})
	return value, err
}

func (s *Store) Put(bucket string, key, value []byte) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucket))
		if b == nil {
			return errors.New("unknown storage bucket")
		}
		return b.Put(key, value)
	})
}

func (s *Store) Delete(bucket string, key []byte) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucket))
		if b == nil {
			return errors.New("unknown storage bucket")
		}
		return b.Delete(key)
	})
}

func (s *Store) Update(fn func(*bolt.Tx) error) error {
	return s.db.Update(fn)
}

func (s *Store) View(fn func(*bolt.Tx) error) error {
	return s.db.View(fn)
}

// Remove expired credentials and ephemeral records. Keep terminal write results
// for one day beyond expiry to aid diagnosis of uncertain outcomes.
func (s *Store) CleanupExpired(now time.Time) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		for _, name := range []string{"oauth_requests", "oauth_codes", "access_tokens", "refresh_tokens", "pending_writes", "audit_events", "api_tokens", "user_sessions"} {
			b := tx.Bucket([]byte(name))
			var keys [][]byte
			if err := b.ForEach(func(k, v []byte) error {
				var rec struct {
					ExpiresAt time.Time `json:"expires_at"`
					Status    string    `json:"status"`
				}
				if err := json.Unmarshal(v, &rec); err != nil {
					return err
				}
				exp := rec.ExpiresAt
				if name == "pending_writes" && rec.Status != "pending" && rec.Status != "approved" {
					exp = exp.Add(24 * time.Hour)
				}
				if !exp.IsZero() && now.After(exp) {
					keys = append(keys, append([]byte(nil), k...))
				}
				return nil
			}); err != nil {
				return err
			}
			for _, k := range keys {
				if err := b.Delete(k); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
