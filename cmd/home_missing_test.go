package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConfigPathDoesNotFallBackToFilesystemRootWithoutHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME is not the Windows home-directory variable")
	}
	t.Setenv("HOME", "")
	oldConfig := cfgFile
	cfgFile = filepath.Join(t.TempDir(), "explicit.yml")
	explicit := cfgFile
	t.Cleanup(func() { cfgFile = oldConfig })
	chdirScope(t, t.TempDir())
	if got := configPath(); got != explicit {
		t.Errorf("configPath() with explicit config and no HOME = %q, want %q", got, explicit)
	}

	cfgFile = ""
	if err := os.WriteFile("nestor.yml", []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := configPath(); got != "nestor.yml" {
		t.Errorf("configPath() with local config and no HOME = %q, want nestor.yml", got)
	}
	if err := os.Remove("nestor.yml"); err != nil {
		t.Fatal(err)
	}
	if got := configPath(); got != "" {
		t.Fatalf("configPath() without a home = %q, want an empty path so callers cannot write under filesystem root", got)
	}
}

func TestSyncRefusesMissingHomeBeforeScanningOrWriting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME is not the Windows home-directory variable")
	}
	t.Setenv("HOME", "")

	work := t.TempDir()
	chdirScope(t, work)
	if err := os.WriteFile(filepath.Join(work, ".bashrc"), []byte("alias ll=ls\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	configDir := t.TempDir()
	cfgPath := filepath.Join(configDir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	oldConfig := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = oldConfig })
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err = runSyncOut(context.Background(), "", &out)
	if err == nil || !strings.Contains(err.Error(), "home directory") {
		t.Errorf("sync error = %v, want a clear home-directory refusal", err)
	}
	if after, readErr := os.ReadFile(cfgPath); readErr != nil {
		t.Fatal(readErr)
	} else if !bytes.Equal(before, after) {
		t.Fatal("sync changed the config despite the missing-home refusal")
	}
	if _, statErr := os.Stat(filepath.Join(configDir, "dotfiles")); !os.IsNotExist(statErr) {
		t.Fatalf("sync created a dotfiles source dir despite refusing (stat error: %v)", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(work, ".config")); !os.IsNotExist(statErr) {
		t.Fatalf("sync scanned the cwd as HOME and created .config: %v", statErr)
	}
}
