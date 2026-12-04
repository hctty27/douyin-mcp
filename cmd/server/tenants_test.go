package main

import (
	"testing"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/store"
)

func TestTenantRegistrySeparatesUserWorkspaces(t *testing.T) {
	globalDB, err := store.Open(t.TempDir() + "/global.db")
	if err != nil {
		t.Fatal(err)
	}
	defer globalDB.Close()
	manager := accounts.New(globalDB, "https://mcp.example.com")
	alice, err := manager.Register("alice@example.com", "correct-horse-battery-staple")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := manager.Register("bob@example.com", "another-correct-password")
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	cfg := config{
		DataDir: root + "/data", CLIAuthDir: root + "/douyin-auth",
		CLIHome: root + "/home", UploadDir: root + "/uploads",
		CLIPath: "/bin/true", PublicBaseURL: "https://mcp.example.com",
	}
	registry := newTenantRegistry(cfg, nil, manager)
	defer registry.Close()

	aliceApp, err := registry.Get(alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	bobApp, err := registry.Get(bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if aliceApp == bobApp || aliceApp.DB == bobApp.DB || aliceApp.Upload == bobApp.Upload {
		t.Fatal("users share application state or upload manager")
	}
	if aliceApp.UserID != alice.ID || bobApp.UserID != bob.ID {
		t.Fatalf("tenant identity mismatch: Alice=%q Bob=%q", aliceApp.UserID, bobApp.UserID)
	}
	if aliceApp.CLI.AuthDir == bobApp.CLI.AuthDir || aliceApp.CLI.Home == bobApp.CLI.Home {
		t.Fatal("users share Douyin CLI credentials or home directories")
	}
	if err := aliceApp.DB.Put("pending_writes", []byte("alice-only"), []byte("private")); err != nil {
		t.Fatal(err)
	}
	if _, err := bobApp.DB.Get("pending_writes", []byte("alice-only")); err == nil {
		t.Fatal("Bob can read Alice's pending write")
	}
}
