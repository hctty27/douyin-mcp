package mcpserver

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"time"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
	bolt "go.etcd.io/bbolt"
)

// nativeApprovalBinding is internal state, never a tool argument. The caller
// must derive identity from authenticated transport credentials and establish
// that the host reliably collects user consent before invoking these helpers.
type nativeApprovalBinding struct {
	ClientID  string `json:"client_id"`
	Challenge string `json:"challenge"`
}

type nativePendingWrite struct {
	pendingWrite
	Native nativeApprovalBinding `json:"native"`
}

func nativeOwner(userID string) string {
	if userID == "" {
		return "owner"
	}
	return userID
}

// beginNativeApproval atomically moves a prepared operation out of the legacy
// browser approval state. The existing browser handler and claim function
// cannot approve or claim native_pending records.
func beginNativeApproval(db *store.Store, code, userID, clientID string, now time.Time) (nativePendingWrite, error) {
	var p nativePendingWrite
	if clientID == "" || userID == "" {
		return p, errors.New("authenticated client identity required")
	}
	challenge, err := confirmationCode()
	if err != nil {
		return p, err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("pending_writes"))
		if b == nil {
			return errors.New("pending-write storage unavailable")
		}
		raw := b.Get([]byte(code))
		if raw == nil || json.Unmarshal(raw, &p) != nil || p.Code != code ||
			nativeOwner(p.UserID) != userID || p.Status != "pending" ||
			!now.Before(p.ExpiresAt) {
			return errors.New("invalid, expired, foreign or already claimed operation")
		}
		if err := nativePolicyAllows(tx, userID, p.Operation); err != nil {
			return err
		}
		p.Status = "native_pending"
		p.Native = nativeApprovalBinding{ClientID: clientID, Challenge: challenge}
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		return b.Put([]byte(code), raw)
	})
	if err != nil {
		return nativePendingWrite{}, err
	}
	return p, nil
}

// resolveNativeApproval consumes a single challenge atomically. Only a
// trusted host's verified response can be passed here by the transport
// adapter. An affirmative protocol value alone is NOT proof of human consent.
func resolveNativeApproval(db *store.Store, code, userID, clientID, challenge, action string, now time.Time) (pendingWrite, error) {
	var p nativePendingWrite
	if userID == "" || clientID == "" || challenge == "" {
		return pendingWrite{}, errors.New("authenticated approval identity required")
	}
	if action != "accept" && action != "decline" && action != "cancel" {
		return pendingWrite{}, errors.New("invalid approval decision")
	}
	err := db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("pending_writes"))
		if b == nil {
			return errors.New("pending-write storage unavailable")
		}
		raw := b.Get([]byte(code))
		if raw == nil || json.Unmarshal(raw, &p) != nil || p.Code != code ||
			nativeOwner(p.UserID) != userID || p.Native.ClientID != clientID ||
			subtle.ConstantTimeCompare([]byte(p.Native.Challenge), []byte(challenge)) != 1 ||
			p.Status != "native_pending" || !now.Before(p.ExpiresAt) {
			return errors.New("invalid, expired, foreign or consumed native approval")
		}
		if action == "accept" {
			if err := nativePolicyAllows(tx, userID, p.Operation); err != nil {
				return err
			}
			p.Status = "executing"
		} else {
			p.Status = "denied"
		}
		// Persist without challenge material. Terminal and executing states
		// are both unusable for any later approval or claim.
		raw, err := json.Marshal(p.pendingWrite)
		if err != nil {
			return err
		}
		return b.Put([]byte(code), raw)
	})
	if err != nil {
		return pendingWrite{}, err
	}
	return p.pendingWrite, nil
}

func nativePolicyAllows(tx *bolt.Tx, userID, operation string) error {
	if userID != "owner" && operation == "self.update" {
		return errors.New("administrator-only operation")
	}
	accountID := userID
	if userID == "owner" {
		accountID = oauth.DefaultAccountID
	}
	b := tx.Bucket([]byte("account_policies"))
	if b == nil {
		return errors.New("account policy storage unavailable")
	}
	var policy oauth.AccountPolicy
	raw := b.Get([]byte(accountID))
	if raw == nil || json.Unmarshal(raw, &policy) != nil || !accountAllows(policy, operationPermission(operation)) {
		return errors.New("account permission denied")
	}
	return nil
}
