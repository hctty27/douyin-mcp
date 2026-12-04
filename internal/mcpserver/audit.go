package mcpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hctty27/douyin-mcp/internal/oauth"
	bolt "go.etcd.io/bbolt"
)

type auditEvent struct {
	At         time.Time `json:"at"`
	AccountID  string    `json:"account_id"`
	ExpiresAt  time.Time `json:"expires_at"`
	ClientID   string    `json:"client_id,omitempty"`
	ClientName string    `json:"client_name"`
	Tool       string    `json:"tool"`
	Permission string    `json:"permission"`
	Outcome    string    `json:"outcome"`
	StatusCode int       `json:"status_code"`
	DurationMS int64     `json:"duration_ms"`
}

var auditSequence atomic.Uint64

func requiredToolPermission(name string) string {
	switch {
	case strings.Contains(name, "avatar"), strings.Contains(name, "high_code"),
		name == "douyin_create_audio_upload_link", name == "douyin_create_zip_upload_link":
		return "avatar"
	case name == "douyin_prepare_cli_update":
		return "maintenance"
	case name == "douyin_prepare_write", name == "douyin_confirm_write",
		name == "douyin_prepare_video_upload", name == "douyin_prepare_image_upload",
		name == "douyin_create_video_upload_link", name == "douyin_create_image_upload_link":
		return "write"
	case name == "douyin_auth_login_begin", name == "douyin_auth_login_complete",
		name == "douyin_auth_status", name == "douyin_user_profile",
		name == "douyin_user_likes", name == "douyin_user_favorites",
		name == "douyin_user_mutuals", name == "douyin_user_following",
		name == "douyin_user_follower_count", name == "douyin_video_list",
		name == "douyin_video_get", name == "douyin_video_text",
		name == "douyin_video_parse", name == "douyin_search_video",
		name == "douyin_search_all", name == "douyin_search_image_text",
		name == "douyin_search_users", name == "douyin_search_vision",
		name == "douyin_comment_list", name == "douyin_comment_reply_list",
		name == "douyin_history_video", name == "douyin_history_live",
		name == "douyin_history_comment", name == "douyin_history_search",
		name == "douyin_self_update_check":
		return "read"
	default:
		// Fail closed for tools added in a future release until their group
		// is explicitly classified here. Unknown tools are denied for all connections.
		return "unknown"
	}
}

func accountAllows(policy oauth.AccountPolicy, permission string) bool {
	for _, p := range policy.Permissions {
		if p == permission {
			return true
		}
	}
	return false
}

type auditCall struct {
	ID   json.RawMessage
	Tool string
}

func parseAuditCall(body []byte) []auditCall {
	var request struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &request) == nil && request.Method == "tools/call" && request.Params.Name != "" {
		return []auditCall{{ID: request.ID, Tool: limitAuditText(request.Params.Name, 128)}}
	}
	var batch []json.RawMessage
	if json.Unmarshal(body, &batch) != nil || len(batch) == 0 || len(batch) > 20 {
		return nil
	}
	var calls []auditCall
	for _, raw := range batch {
		var item struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if json.Unmarshal(raw, &item) == nil && item.Method == "tools/call" && item.Params.Name != "" {
			calls = append(calls, auditCall{ID: item.ID, Tool: limitAuditText(item.Params.Name, 128)})
		}
	}
	return calls
}

type auditResponseWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *auditResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *auditResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.body.Len() < 64<<10 {
		remaining := (64 << 10) - w.body.Len()
		if len(p) > remaining {
			_, _ = w.body.Write(p[:remaining])
		} else {
			_, _ = w.body.Write(p)
		}
	}
	return w.ResponseWriter.Write(p)
}

func limitAuditText(value string, max int) string {
	value = strings.TrimSpace(value)
	if runes := []rune(value); len(runes) > max {
		return string(runes[:max])
	}
	return value
}

func (s *Server) recordAudit(event auditEvent) {
	event.ClientName = limitAuditText(event.ClientName, 80)
	event.Tool = limitAuditText(event.Tool, 128)
	event.Permission = limitAuditText(event.Permission, 24)
	event.Outcome = limitAuditText(event.Outcome, 24)
	event.At = time.Now().UTC()
	event.ExpiresAt = event.At.Add(30 * 24 * time.Hour)
	key := fmt.Sprintf("%020d-%010d", event.At.UnixNano(), auditSequence.Add(1))
	raw, err := json.Marshal(event)
	if err != nil {
		return
	}
	_ = s.DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("audit_events"))
		if err := b.Put([]byte(key), raw); err != nil {
			return err
		}
		if b.Stats().KeyN > 10000 {
			c := b.Cursor()
			for i := 0; i < 1000; i++ {
				k, _ := c.First()
				if k == nil {
					break
				}
				if err := b.Delete(k); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func responseOutcome(status int, body []byte) string {
	if status < 200 || status >= 300 {
		return "failed"
	}
	var response struct {
		Error  json.RawMessage `json:"error"`
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if json.Unmarshal(body, &response) == nil && (len(response.Error) > 0 || response.Result.IsError) {
		return "failed"
	}
	return "success"
}

// AuditHandler enforces the Douyin account policy for every connected client and records tool name/outcome only.
// Tool arguments, response bodies, bearer tokens and network addresses are never stored.
func (s *Server) AuditHandler(authServer *oauth.Server, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		calls := parseAuditCall(raw)
		if len(calls) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		token := ""
		if strings.HasPrefix(header, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		}
		info, err := authServer.ClientForAccessToken(token)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		policy, policyErr := authServer.GetAccountPolicy(info.AccountID)
		if policyErr != nil {
			policy = oauth.AccountPolicy{AccountID: info.AccountID, Permissions: []string{"read"}}
		}
		for _, call := range calls {
			permission := requiredToolPermission(call.Tool)
			if !accountAllows(policy, permission) {
				s.recordAudit(auditEvent{AccountID: info.AccountID, ClientID: info.ID, ClientName: info.Name, Tool: call.Tool, Permission: permission, Outcome: "denied", StatusCode: http.StatusForbidden})
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusForbidden)
				id := call.ID
				if len(id) == 0 {
					id = []byte("null")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": json.RawMessage(id),
					"error": map[string]any{"code": -32003, "message": "Tool permission denied by the service owner", "data": map[string]string{"required_permission": permission}},
				})
				return
			}
		}
		started := time.Now()
		capture := &auditResponseWriter{ResponseWriter: w}
		next.ServeHTTP(capture, r)
		status := capture.status
		if status == 0 {
			status = http.StatusOK
		}
		outcome := responseOutcome(status, capture.body.Bytes())
		for _, call := range calls {
			s.recordAudit(auditEvent{AccountID: info.AccountID, ClientID: info.ID, ClientName: info.Name, Tool: call.Tool, Permission: requiredToolPermission(call.Tool), Outcome: outcome, StatusCode: status, DurationMS: time.Since(started).Milliseconds()})
		}
	})
}
