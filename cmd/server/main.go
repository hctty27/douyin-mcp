package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/cli"
	"github.com/hctty27/douyin-mcp/internal/mcpserver"
	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
	"github.com/hctty27/douyin-mcp/internal/upload"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type config struct {
	HTTPAddr      string
	PublicBaseURL string
	DataDir       string
	StateDBPath   string
	CLIPath       string
	CLIAuthDir    string
	CLIHome       string
	OwnerPassword string
	UploadDir     string
	NativeOnly    bool
	NativeClients string
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		healthcheck()
		return
	}
	if len(os.Args) > 1 && os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: douyin-mcp [serve|healthcheck]")
		os.Exit(2)
	}
	if err := serve(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func loadConfig() (config, error) {
	c := config{
		HTTPAddr:      env("HTTP_ADDR", ":8080"),
		PublicBaseURL: strings.TrimRight(env("PUBLIC_BASE_URL", "https://douyin-mcp.hcsi.cc"), "/"),
		DataDir:       env("DATA_DIR", "/data"),
		CLIPath:       env("DOUYIN_OPEN_CLI", "/usr/local/bin/douyin-open-cli"),
		CLIAuthDir:    env("DOUYIN_OPEN_CLI_AUTH_DIR", "/data/douyin-auth"),
		CLIHome:       env("HOME", "/data/home"),
		UploadDir:     env("UPLOAD_DIR", "/data/uploads"),
	}
	c.NativeOnly = env("NATIVE_APPROVAL_ONLY", "false") == "true"
	c.NativeClients = env("NATIVE_APPROVAL_CLIENT_IDS", "")
	c.StateDBPath = env("STATE_DB_PATH", filepath.Join(c.DataDir, "state.db"))
	u, err := url.Parse(c.PublicBaseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, errors.New("PUBLIC_BASE_URL must be an HTTPS origin without credentials, query or fragment")
	}
	secretPath := env("OWNER_PASSWORD_FILE", "/run/secrets/owner_password")
	secret, err := os.ReadFile(secretPath)
	if err != nil {
		return c, fmt.Errorf("read owner password secret: %w", err)
	}
	c.OwnerPassword = strings.TrimSpace(string(secret))
	if len(c.OwnerPassword) < 24 {
		return c, errors.New("owner password secret must contain at least 24 characters")
	}
	return c, nil
}

func serve() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.CLIPath); err != nil {
		return fmt.Errorf("Douyin Open CLI not found at configured path: %w", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.CLIAuthDir, 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.CLIHome, 0700); err != nil {
		return err
	}

	db, err := store.Open(cfg.StateDBPath)
	if err != nil {
		return fmt.Errorf("open private state database: %w", err)
	}
	defer db.Close()

	runner := &cli.Runner{Binary: cfg.CLIPath, AuthDir: cfg.CLIAuthDir, Home: cfg.CLIHome}
	uploads, err := upload.New(db, cfg.UploadDir, cfg.PublicBaseURL)
	if err != nil {
		return fmt.Errorf("initialize upload storage: %w", err)
	}

	app := mcpserver.New(runner, db, uploads, cfg.PublicBaseURL, cfg.OwnerPassword)
	app.SetNativeApprovalOnly(cfg.NativeOnly, cfg.NativeClients)
	oauthServer := oauth.New(db, cfg.PublicBaseURL, cfg.OwnerPassword)
	userAccounts := accounts.New(db, cfg.PublicBaseURL)
	oauthServer.SetAccountManager(userAccounts)
	tenants := newTenantRegistry(cfg, app, userAccounts)
	defer tenants.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "douyin-mcp"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(cfg.CLIPath); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "reason": "douyin CLI unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "service": "douyin-mcp"})
	})

	oauthServer.Register(mux)
	userAccounts.RegisterHTTPHandlers(mux)
	app.RegisterPortal(mux, oauthServer)
	registerAccountPortal(mux, cfg.PublicBaseURL, userAccounts, oauthServer, tenants)

	// Resolve private browser links only within the authenticated user's workspace.
	var approvalHandlers sync.Map
	browserTenant := func(w http.ResponseWriter, r *http.Request, matches func(*mcpserver.Server) bool) *mcpserver.Server {
		if user, err := userAccounts.CurrentUser(r); err == nil {
			tenant, err := tenants.Get(user.ID)
			if err == nil && matches(tenant) {
				return tenant
			}
			http.NotFound(w, r)
			return nil
		}
		if matches(app) {
			return app
		}
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "/login?return_to="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		} else {
			http.Error(w, "Login required", http.StatusUnauthorized)
		}
		return nil
	}
	mux.Handle("/approve/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.NativeOnly {
			http.Error(w, "Browser business approval disabled", http.StatusGone)
			return
		}
		code := strings.TrimPrefix(r.URL.Path, "/approve/")
		tenant := browserTenant(w, r, func(t *mcpserver.Server) bool { return t.HasPendingWrite(code) })
		if tenant != nil {
			h, _ := approvalHandlers.LoadOrStore(tenant, tenant.ApprovalHandler())
			h.(http.Handler).ServeHTTP(w, r)
		}
	}))
	mux.Handle("/login/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/login/"), "/", 2)[0]
		tenant := browserTenant(w, r, func(t *mcpserver.Server) bool { return t.HasLoginToken(token) })
		if tenant != nil {
			tenant.LoginHandler().ServeHTTP(w, r)
		}
	}))
	mux.Handle("/upload/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/upload/"), "/", 2)[0]
		tenant := browserTenant(w, r, func(t *mcpserver.Server) bool { return t.Upload.HasToken(token) })
		if tenant != nil {
			tenant.Upload.Handler().ServeHTTP(w, r)
		}
	}))

	streamable := tenantMCPHandler(tenants, oauthServer, cfg)
	registerMCPRoutes(mux, streamable)

	handler := securityHeaders(limitPublicRequests(mux))
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       120 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}

	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				now := time.Now().UTC()
				if err := db.CleanupExpired(now); err != nil {
					slog.Warn("owner state cleanup failed", "error", err)
				}
				if err := uploads.Cleanup(now); err != nil {
					slog.Warn("owner upload cleanup failed", "error", err)
				}
				for _, tenant := range tenants.All() {
					if tenant == app {
						continue
					}
					if err := tenant.DB.CleanupExpired(now); err != nil {
						slog.Warn("user state cleanup failed", "user_id", tenant.UserID, "error", err)
					}
					if err := tenant.Upload.Cleanup(now); err != nil {
						slog.Warn("user upload cleanup failed", "user_id", tenant.UserID, "error", err)
					}
				}
			case <-shutdownSignal():
				return
			}
		}
	}()

	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	slog.Info("Douyin MCP server starting",
		"addr", cfg.HTTPAddr,
		"public_url", cfg.PublicBaseURL,
		"mcp_endpoint", cfg.PublicBaseURL+"/mcp",
		"cli_path", cfg.CLIPath,
		"oauth", "authorization_code_pkce_dcr",
	)
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(listener)
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-sigCtx.Done():
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return server.Shutdown(ctx)
	}
}

func registerMCPRoutes(mux *http.ServeMux, handler http.Handler) {
	mux.Handle("/mcp", handler)
	mux.Handle("/mcp/", handler)
}

func tenantMCPHandler(tenants *tenantRegistry, oauthServer *oauth.Server, cfg config) http.Handler {
	var handlers sync.Map
	dispatch := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Fields(r.Header.Get("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			http.Error(w, "Missing bearer token", http.StatusUnauthorized)
			return
		}
		info, err := oauthServer.ClientForAccessToken(parts[1])
		if err != nil {
			http.Error(w, "Invalid or revoked MCP credential", http.StatusUnauthorized)
			return
		}
		tenant, err := tenants.Get(info.UserID)
		if err != nil {
			http.Error(w, "User workspace unavailable", http.StatusForbidden)
			return
		}
		if cached, ok := handlers.Load(info.UserID); ok {
			cached.(http.Handler).ServeHTTP(w, r)
			return
		}
		server := tenant.Build()
		getServer := func(*http.Request) *mcp.Server { return server }
		next := mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{
			Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20,
		})
		cached, _ := handlers.LoadOrStore(info.UserID, tenant.AuditHandler(oauthServer, next))
		cached.(http.Handler).ServeHTTP(w, r)
	})
	return auth.RequireBearerToken(oauthServer.VerifyBearerToken, &auth.RequireBearerTokenOptions{
		Scopes: []string{"mcp"}, ResourceMetadataURL: cfg.PublicBaseURL + "/.well-known/oauth-protected-resource",
	})(dispatch)
}

func healthcheck() {
	target := env("HEALTH_URL", "http://127.0.0.1:8080/healthz")
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(target)
	if err != nil {
		os.Exit(1)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func shutdownSignal() <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		close(ch)
	}()
	return ch
}

// Global bounded per-endpoint budget: does not trust spoofable forwarding headers.
func limitPublicRequests(next http.Handler) http.Handler {
	type budget struct {
		start time.Time
		count int
	}
	var mu sync.Mutex
	budgets := map[string]budget{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path
		limit := 0
		switch key {
		case "/oauth/register":
			limit = 20
		case "/oauth/authorize":
			limit = 60
		case "/oauth/token":
			limit = 120
		case "/oauth/revoke":
			limit = 30
		case "/mcp", "/mcp/":
			limit = 180
		case "/admin/login", "/login":
			limit = 20
		case "/register":
			limit = 10
		case "/logout":
			limit = 30
		case "/account/douyin-login":
			limit = 20
		case "/account/permissions", "/account/tokens/create", "/account/tokens/revoke", "/account/clients/revoke":
			limit = 60
		case "/admin/logout", "/admin/douyin-login", "/admin/account/permissions", "/admin/tokens/create", "/admin/tokens/revoke", "/admin/clients/revoke":
			limit = 60
		default:
			if strings.HasPrefix(key, "/login/") {
				key = "/login/"
				limit = 60
			}
			if strings.HasPrefix(key, "/approve/") {
				key = "/approve/"
				limit = 60
			}
			if strings.HasPrefix(key, "/upload/") {
				key = "/upload/"
				limit = 300
			}
		}
		if limit > 0 {
			mu.Lock()
			b := budgets[key]
			now := time.Now()
			if now.Sub(b.start) >= time.Minute {
				b = budget{start: now}
			}
			if b.count >= limit {
				mu.Unlock()
				w.Header().Set("Retry-After", "60")
				http.Error(w, "Too many requests", 429)
				return
			}
			b.count++
			budgets[key] = b
			mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}
