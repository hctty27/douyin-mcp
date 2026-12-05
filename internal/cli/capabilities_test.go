package cli

import (
	"fmt"
	"testing"
)

func TestDiscoverReducedCLICommands(t *testing.T) {
	help := map[string]string{
		"":      "Available Commands:\n  auth  Authorization\n  help  Help\n  self  Update\n  user  Favorites\n  video  Videos\n\nFlags:\n  --help  help\n",
		"auth":  "Available Commands:\n  login  Login\n  logout  Logout\n  status  Status\n\n",
		"self":  "Available Commands:\n  update  Update\n\n",
		"user":  "Available Commands:\n  favorites  Favorites\n\n",
		"video": "Available Commands:\n  list  List\n  parse  Parse\n  text  Text\n\n",
	}
	got, err := discoverCommands(func(group string) (string, error) {
		value, ok := help[group]
		if !ok {
			return "", fmt.Errorf("unexpected group %s", group)
		}
		return value, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auth login", "auth status", "auth logout", "user favorites", "video list", "video text", "video parse", "self update"} {
		if !got.Has(name) {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"video get", "video publish", "comment create", "avatar create", "search video"} {
		if got.Has(name) {
			t.Errorf("unexpected %s", name)
		}
	}
}

func TestDiscoverFailsClosedOnUnknownHelp(t *testing.T) {
	if _, err := discoverCommands(func(string) (string, error) { return "unrecognized output", nil }); err == nil {
		t.Fatal("unrecognized root help accepted")
	}
}
