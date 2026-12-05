package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxOutputBytes = 8 << 20
	defaultTimeout = 90 * time.Second
	uploadTimeout  = 45 * time.Minute
)

type Runner struct {
	mu      sync.Mutex
	Binary  string
	AuthDir string
	Home    string
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() >= b.max {
		return len(p), nil
	}
	remaining := b.max - b.buf.Len()
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) String() string { return b.buf.String() }

func (r *Runner) Run(ctx context.Context, timeout time.Duration, args ...string) (map[string]any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(args) > 0 && args[0] == "self" {
		return nil, errors.New("CLI maintenance is disabled; deploy a tested server release")
	}
	if r.Binary == "" {
		return nil, errors.New("Douyin CLI binary is not configured")
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err := os.MkdirAll(r.AuthDir, 0700); err != nil {
		return nil, fmt.Errorf("prepare isolated Douyin auth directory: %w", err)
	}
	if err := os.MkdirAll(r.Home, 0700); err != nil {
		return nil, fmt.Errorf("prepare CLI home directory: %w", err)
	}

	cmdArgs := append([]string(nil), args...)
	cmdArgs = append(cmdArgs, "--output", "json")
	cmd := exec.CommandContext(runCtx, r.Binary, cmdArgs...)
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + r.Home,
		"TZ=Asia/Shanghai",
		"DOUYIN_OPEN_CLI_AUTH_DIR=" + filepath.Clean(r.AuthDir),
	}
	var stdout, stderr limitedBuffer
	stdout.max, stderr.max = maxOutputBytes, 1<<20
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()
	raw := strings.TrimSpace(stdout.String())
	result := map[string]any{}
	if raw != "" {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if decodeErr := decoder.Decode(&result); decodeErr != nil {
			if err != nil {
				return nil, fmt.Errorf("Douyin CLI failed: %s", safeText(stderr.String(), 500))
			}
			return nil, errors.New("Douyin CLI returned non-JSON output; operation result cannot be verified")
		}
	}

	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return result, fmt.Errorf("Douyin CLI timed out after %s; verify the remote operation before retrying", timeout)
		}
		message := cliErrorMessage(result)
		if message == "" {
			message = safeText(stderr.String(), 500)
		}
		if message == "" {
			message = err.Error()
		}
		return result, fmt.Errorf("Douyin CLI: %s", message)
	}
	if ok, exists := result["ok"].(bool); exists && !ok {
		if message := cliErrorMessage(result); message != "" {
			return result, fmt.Errorf("Douyin CLI: %s", message)
		}
		return result, errors.New("Douyin CLI reported a failed operation")
	}
	if raw == "" {
		return nil, errors.New("Douyin CLI returned no result")
	}
	return result, nil
}

func cliErrorMessage(result map[string]any) string {
	// Prefer the final structured business error over unrelated stderr warnings.
	if detail, ok := result["error"].(map[string]any); ok {
		code, _ := detail["code"].(string)
		message, _ := detail["message"].(string)
		if code != "" || message != "" {
			return safeText(strings.TrimSpace(code + " " + message), 500)
		}
	}
	for _, key := range []string{"err_msg", "error", "message"} {
		if value, ok := result[key].(string); ok && value != "" {
			return safeText(value, 500)
		}
	}
	if errNo, ok := result["err_no"]; ok && fmt.Sprint(errNo) != "0" {
		return "service returned err_no=" + fmt.Sprint(errNo)
	}
	return ""
}

func safeText(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if len(s) > max {
		s = s[:max] + "…"
	}
	return strings.TrimSpace(s)
}

func (r *Runner) AuthStatus(ctx context.Context) (map[string]any, error) {
	return r.Run(ctx, defaultTimeout, "auth", "status")
}

func (r *Runner) AuthLoginBegin(ctx context.Context) (map[string]any, error) {
	return r.Run(ctx, 2*time.Minute, "auth", "login", "--begin")
}

func (r *Runner) AuthLoginComplete(ctx context.Context) (map[string]any, error) {
	return r.Run(ctx, 2*time.Minute, "auth", "login", "--complete")
}
