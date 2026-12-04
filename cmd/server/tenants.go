package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/cli"
	"github.com/hctty27/douyin-mcp/internal/mcpserver"
	"github.com/hctty27/douyin-mcp/internal/store"
	"github.com/hctty27/douyin-mcp/internal/upload"
)

type tenantRegistry struct {
	cfg      config
	accounts *accounts.Manager
	owner    *mcpserver.Server

	mu     sync.Mutex
	apps   map[string]*mcpserver.Server
	stores map[string]*store.Store
}

func newTenantRegistry(cfg config, owner *mcpserver.Server, manager *accounts.Manager) *tenantRegistry {
	return &tenantRegistry{
		cfg: cfg, accounts: manager, owner: owner,
		apps: make(map[string]*mcpserver.Server), stores: make(map[string]*store.Store),
	}
}

func (r *tenantRegistry) Get(userID string) (*mcpserver.Server, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, errors.New("missing user identity")
	}
	if userID == "owner" {
		return r.owner, nil
	}
	user, err := r.accounts.UserByID(userID)
	if err != nil {
		return nil, errors.New("user account is unavailable")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if app := r.apps[user.ID]; app != nil {
		return app, nil
	}

	// User IDs are generated as base64url random values. Still validate before
	// using them as path components so corrupted records cannot escape DATA_DIR.
	if len(user.ID) < 20 || len(user.ID) > 64 || strings.ContainsAny(user.ID, "/\\.") {
		return nil, errors.New("invalid user identity")
	}
	stateDir := filepath.Join(r.cfg.DataDir, "accounts", user.ID)
	authDir := filepath.Join(r.cfg.CLIAuthDir, "accounts", user.ID)
	homeDir := filepath.Join(r.cfg.CLIHome, "accounts", user.ID)
	uploadDir := filepath.Join(r.cfg.UploadDir, "accounts", user.ID)
	for _, dir := range []string{stateDir, authDir, homeDir, uploadDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	db, err := store.Open(filepath.Join(stateDir, "state.db"))
	if err != nil {
		return nil, err
	}
	uploads, err := upload.New(db, uploadDir, r.cfg.PublicBaseURL)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	runner := &cli.Runner{Binary: r.cfg.CLIPath, AuthDir: authDir, Home: homeDir}
	app := mcpserver.New(runner, db, uploads, r.cfg.PublicBaseURL, "")
	app.SetUserContext(user.ID, r.accounts)
	r.apps[user.ID] = app
	r.stores[user.ID] = db
	return app, nil
}

func (r *tenantRegistry) All() []*mcpserver.Server {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*mcpserver.Server, 0, len(r.apps)+1)
	if r.owner != nil {
		out = append(out, r.owner)
	}
	for _, app := range r.apps {
		out = append(out, app)
	}
	return out
}

func (r *tenantRegistry) loadAllUsers() {
	users, err := r.accounts.ListUsers()
	if err != nil {
		return
	}
	for _, user := range users {
		_, _ = r.Get(user.ID)
	}
}

func (r *tenantRegistry) FindPendingWrite(code string) *mcpserver.Server {
	for _, app := range r.All() {
		if app.HasPendingWrite(code) {
			return app
		}
	}
	r.loadAllUsers()
	for _, app := range r.All() {
		if app.HasPendingWrite(code) {
			return app
		}
	}
	return nil
}

func (r *tenantRegistry) FindLoginToken(token string) *mcpserver.Server {
	for _, app := range r.All() {
		if app.HasLoginToken(token) {
			return app
		}
	}
	return nil
}

func (r *tenantRegistry) FindUploadToken(token string) *mcpserver.Server {
	for _, app := range r.All() {
		if app.Upload != nil && app.Upload.HasToken(token) {
			return app
		}
	}
	r.loadAllUsers()
	for _, app := range r.All() {
		if app.Upload != nil && app.Upload.HasToken(token) {
			return app
		}
	}
	return nil
}

func (r *tenantRegistry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, db := range r.stores {
		_ = db.Close()
	}
	r.stores = nil
	r.apps = nil
}
