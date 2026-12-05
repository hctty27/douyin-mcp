package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedRunnerRejectsSelfCommands(t *testing.T) {
	r := &Runner{}
	for _, args := range [][]string{{"self", "update"}, {"self", "update", "--check"}} {
		if _, err := r.Run(context.Background(), 0, args...); err == nil || !strings.Contains(err.Error(), "maintenance is disabled") {
			t.Fatalf("self command was not blocked: %v", err)
		}
	}
}

func TestBusinessResultTakesPrecedenceOverUpdateWarning(t *testing.T) {
	for _, tc := range []struct {
		name, output, exit, want string
	}{
		{"success", `{"ok":true,"data":{"count":1}}`, "0", ""},
		{"business failure", `{"ok":false,"error":{"code":"AUTH_REQUIRED","message":"login needed"}}`, "1", "AUTH_REQUIRED login needed"},
		{"failure with zero exit", `{"ok":false,"error":{"code":"INVALID_ARGUMENT","message":"unknown command"}}`, "0", "INVALID_ARGUMENT unknown command"},
		{"no result", "", "1", "update failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "cli")
			script := "#!/bin/sh\nprintf '%s\\n' 'update failed' >&2\nprintf '%s' '" + tc.output + "'\nexit " + tc.exit + "\n"
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			r := &Runner{Binary: bin, AuthDir: filepath.Join(dir, "auth"), Home: filepath.Join(dir, "home")}
			result, err := r.Run(context.Background(), 0, "video", "list")
			if tc.want == "" {
				if err != nil || result["ok"] != true {
					t.Fatalf("business result lost: %v %v", result, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}
