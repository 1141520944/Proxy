package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigLookup(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	exeDir := t.TempDir()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		t.Helper()
		cfg, err := loadConfig(path, exeDir)
		if err != nil || cfg.Server != want {
			t.Fatalf("loadConfig(%q) got %q, %v, want %q", path, cfg.Server, err, want)
		}
	}
	if _, err := loadConfig("", exeDir); err == nil || !strings.Contains(err.Error(), "-config") {
		t.Fatalf("missing startup instructions: %v", err)
	}
	write("client.json", `{"server":"working-directory"}`)
	check("", "working-directory")
	bundled := filepath.Join(exeDir, "client.json")
	write(bundled, `{"server":"bundled"}`)
	check("", "bundled")
	write("custom.json", `{"server":"explicit"}`)
	check("custom.json", "explicit")
	if _, err := loadConfig("missing.json", exeDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected explicit path error, got %v", err)
	}
	write(bundled, "{")
	if _, err := loadConfig("", exeDir); err == nil {
		t.Fatal("invalid bundled configuration was ignored")
	}
}
