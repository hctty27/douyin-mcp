package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CommandSet is an immutable snapshot of advertised CLI commands. It describes
// syntax availability, not account authorization or live API availability.
type CommandSet map[string]bool

func (c CommandSet) Has(command string) bool {
	return c[command]
}

// DiscoverCommands uses help only: no login, API request, update, or user data.
// Only command groups used by this application are inspected.
func DiscoverCommands(ctx context.Context, binary string) (CommandSet, error) {
	dir, err := os.MkdirTemp("", "douyin-command-help-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	readHelp := func(group string) (string, error) {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		args := append(strings.Fields(group), "--help")
		cmd := exec.CommandContext(callCtx, binary, args...)
		cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + dir, "TZ=Asia/Shanghai"}
		var stdout, stderr limitedBuffer
		stdout.max, stderr.max = 256<<10, 32<<10
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("help for %q failed: %w", group, err)
		}
		return stdout.String(), nil
	}
	return discoverCommands(readHelp)
}

func discoverCommands(readHelp func(string) (string, error)) (CommandSet, error) {
	commands := make(CommandSet)
	for _, group := range []string{
		"", "auth", "video", "user", "search", "comment", "history", "avatar", "self",
		"avatar biz", "avatar biz runtime", "avatar profile", "avatar voice",
		"avatar comment", "avatar message", "avatar agreement", "high-code-avatar",
		"high-code-avatar code", "high-code-avatar publish",
	} {
		if group != "" && !commands.Has(group) {
			continue
		}
		help, err := readHelp(group)
		if err != nil {
			return nil, err
		}
		children := helpCommands(help)
		if group == "" && len(children) == 0 {
			return nil, fmt.Errorf("CLI help does not advertise commands")
		}
		for _, name := range children {
			commands[strings.TrimSpace(group+" "+name)] = true
		}
	}
	return commands, nil
}

func helpCommands(help string) []string {
	var names []string
	inCommands := false
	for _, line := range strings.Split(help, "\n") {
		if strings.TrimSpace(line) == "Available Commands:" {
			inCommands = true
			continue
		}
		if !inCommands {
			continue
		}
		if strings.TrimSpace(line) == "" || !strings.HasPrefix(line, "  ") {
			break
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] == "help" {
			continue
		}
		valid := true
		for _, ch := range fields[0] {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				valid = false
				break
			}
		}
		if valid {
			names = append(names, fields[0])
		}
	}
	return names
}
