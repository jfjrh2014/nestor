package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jfjrh2014/nestor/internal/config"
)

// writeTestConfig writes a minimal valid nestor.yml to path and returns it.
// The dotfiles source dir is a subdirectory of the config's own dir, so tests
// never write into machine-wide paths.
func writeTestConfig(t *testing.T, path string) {
	t.Helper()
	content := fmt.Sprintf(`version: 1
packages:
  common:
    - git
dotfiles:
  source: %s
  strategy: copy
  templates: []
secrets:
  provider: env
  mappings: []
shells:
  default: bash
`, filepath.Join(filepath.Dir(path), "dotfiles"))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAddPackage(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addPackage("ripgrep", "", &out); err != nil {
		t.Fatalf("addPackage: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add: %v", err)
	}
	found := false
	for _, p := range cfg.Packages.Common {
		if p == "ripgrep" {
			found = true
		}
	}
	if !found {
		t.Error("ripgrep not in common packages after add")
	}
}

func TestAddPackageDuplicate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addPackage("git", "", &out); err != nil {
		t.Fatalf("addPackage: %v", err)
	}
	if !strings.Contains(out.String(), "already in common") {
		t.Errorf("expected duplicate message, got: %s", out.String())
	}

	// Config should be unchanged — only one git entry
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, p := range cfg.Packages.Common {
		if p == "git" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected 1 git entry, got %d", count)
	}
}

func TestAddDotfile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	// addDotfile resolves ~ against the real home: pin HOME to the temp dir
	// and create the source file there, so the test is deterministic.
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("export FOO=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("addDotfile: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add: %v", err)
	}
	if len(cfg.Dotfiles.Templates) != 1 {
		t.Fatalf("expected 1 template, got %d", len(cfg.Dotfiles.Templates))
	}
	if cfg.Dotfiles.Templates[0].Dest != "~/.bashrc" {
		t.Errorf("expected dest ~/.bashrc, got %q", cfg.Dotfiles.Templates[0].Dest)
	}

	// The recorded src must exist: add materializes the template into the
	// source dir, otherwise every 'nestor up' reports src-missing.
	tmpl, err := os.ReadFile(filepath.Join(dir, "dotfiles", ".bashrc.tmpl"))
	if err != nil {
		t.Fatalf("template not materialized in source dir: %v", err)
	}
	if string(tmpl) != "export FOO=1\n" {
		t.Errorf("template content = %q, want the source file's content", tmpl)
	}
}

func TestAddDotfileDuplicate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("export FOO=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("first addDotfile: %v", err)
	}
	out.Reset()
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("second addDotfile: %v", err)
	}
	if !strings.Contains(out.String(), "already in config") {
		t.Errorf("expected duplicate message, got: %s", out.String())
	}

	// Config must still load cleanly and have exactly one entry
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after dup: %v", err)
	}
	if len(cfg.Dotfiles.Templates) != 1 {
		t.Errorf("expected 1 template after dup add, got %d", len(cfg.Dotfiles.Templates))
	}
}

// TestAddDotfileRefusesMissingSource pins the session #98 contract: add must
// refuse a dotfile whose source file does not exist (a typo must not be
// fossilized in nestor.yml as a template that reports src-missing forever),
// and the refused add must leave the config byte-for-byte unchanged.
func TestAddDotfileRefusesMissingSource(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	before, _ := os.ReadFile(cfgPath)
	var out bytes.Buffer
	err := addDotfile(filepath.Join(dir, ".does-not-exist"), "", &out)
	if err == nil {
		t.Fatal("expected error for missing source file, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error should say the source was not found, got: %v", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config file was modified despite missing-source refusal")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "dotfiles", ".does-not-exist.tmpl")); statErr == nil {
		t.Error("template materialized despite missing-source refusal")
	}
}

// TestAddDotfileKeepsEditedTemplate pins the working-copy contract shared
// with sync capture: an existing template in the source dir is the user's
// edited copy and must never be re-copied over.
func TestAddDotfileKeepsEditedTemplate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("live content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "dotfiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dotfiles", ".bashrc.tmpl"), []byte("user edits {{ .secret }}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("addDotfile: %v", err)
	}
	if !strings.Contains(out.String(), "kept existing template") {
		t.Errorf("expected keep-existing message, got: %s", out.String())
	}
	tmpl, err := os.ReadFile(filepath.Join(dir, "dotfiles", ".bashrc.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(tmpl) != "user edits {{ .secret }}\n" {
		t.Errorf("working copy was clobbered: %q", tmpl)
	}
}

func TestAddSecretWithTarget(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	// Simulate user providing a dest path and accepting the default pattern
	input := "~/.config/gh/hosts.yml\n\n"
	var out bytes.Buffer
	if err := addSecret("github_token", "", strings.NewReader(input), &out); err != nil {
		t.Fatalf("addSecret: %v", err)
	}

	// The written config MUST pass validate() — this was the core bug.
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add secret: %v", err)
	}
	if len(cfg.Secrets.Mappings) != 1 {
		t.Fatalf("expected 1 mapping, got %d", len(cfg.Secrets.Mappings))
	}
	m := cfg.Secrets.Mappings[0]
	if m.Key != "github_token" {
		t.Errorf("expected key github_token, got %q", m.Key)
	}
	if len(m.Inject) == 0 {
		t.Fatal("inject map is empty — would fail validate() on reload")
	}
}

// TestAddSecretSkipTarget pins the 2026-11-11 contract: skipping the inject
// prompt (blank line, or stdin closed before an answer) refuses the add with
// nestor.yml byte-for-byte unchanged. The old code wrote a mapping with an
// empty inject map and exited 0 — validate() rejects that shape, so every
// later command (list, edit, up) failed to load the config. Covers the base
// and profile branches.
func TestAddSecretSkipTarget(t *testing.T) {
	cases := []struct {
		name, profile, input string
	}{
		{"base blank line", "", "\n"},
		{"base closed stdin", "", ""},
		{"profile blank line", "work", "\n"},
		{"profile closed stdin", "work", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "nestor.yml")
			writeTestConfig(t, cfgPath)
			if tc.profile != "" {
				appendProfilesSection(t, cfgPath, tc.profile)
			}
			before, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			cfgFile = cfgPath
			defer func() { cfgFile = "" }()

			var out bytes.Buffer
			err = addSecret("api_key", tc.profile, strings.NewReader(tc.input), &out)
			if err == nil {
				t.Fatalf("addSecret with skipped target succeeded; want refusal (out: %s)", out.String())
			}
			if !strings.Contains(err.Error(), "needs an inject target") {
				t.Errorf("error = %v, want inject-target refusal", err)
			}
			after, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("config changed on refusal:\n%s", after)
			}
			if _, err := config.Load(cfgPath); err != nil {
				t.Errorf("config no longer loads after refused add: %v", err)
			}
		})
	}
}

// TestWriteConfigRefusesInvalid pins the belt under every add path: a config
// validate() rejects is never written, so no future add-side gap can brick
// nestor.yml. The file on disk stays byte-for-byte as it was.
func TestWriteConfigRefusesInvalid(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Secrets.Mappings = append(cfg.Secrets.Mappings, config.Mapping{Key: "k", Inject: map[string]string{}})
	err = writeConfig(cfgPath, cfg)
	if err == nil || !strings.Contains(err.Error(), "inject is empty") {
		t.Fatalf("writeConfig(invalid) err = %v, want validate refusal", err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("config changed on refusal:\n%s", after)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(matches) != 0 {
		t.Errorf("temp files left behind: %v", matches)
	}

	// Untouched path: a valid config still writes.
	cfg.Secrets.Mappings = cfg.Secrets.Mappings[:len(cfg.Secrets.Mappings)-1]
	cfg.Packages.Common = append(cfg.Packages.Common, "ripgrep")
	if err := writeConfig(cfgPath, cfg); err != nil {
		t.Fatalf("writeConfig(valid): %v", err)
	}
	got, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.Packages.Common); n != 2 {
		t.Errorf("packages after valid write = %v, want git + ripgrep", got.Packages.Common)
	}
}

func TestAddSecretDuplicate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	// First add with a target
	input := "~/.env\nAPI_KEY={{.api_key}}\n"
	var out bytes.Buffer
	if err := addSecret("api_key", "", strings.NewReader(input), &out); err != nil {
		t.Fatalf("first addSecret: %v", err)
	}

	// Second add of same key
	out.Reset()
	input = "\n"
	if err := addSecret("api_key", "", strings.NewReader(input), &out); err != nil {
		t.Fatalf("second addSecret: %v", err)
	}
	if !strings.Contains(out.String(), "already in config") {
		t.Errorf("expected duplicate message, got: %s", out.String())
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	if len(cfg.Secrets.Mappings) != 1 {
		t.Errorf("expected 1 mapping after dup add, got %d", len(cfg.Secrets.Mappings))
	}
}

func TestPromptInjectTarget(t *testing.T) {
	// Both dest and pattern provided
	t.Run("both provided", func(t *testing.T) {
		input := "~/.bashrc\nFOO={{.foo}}\n"
		var out bytes.Buffer
		dest, pattern, err := promptInjectTarget("foo", nil, strings.NewReader(input), &out)
		if err != nil {
			t.Fatalf("promptInjectTarget: %v", err)
		}
		if dest != "~/.bashrc" {
			t.Errorf("dest = %q, want ~/.bashrc", dest)
		}
		if pattern != "FOO={{.foo}}" {
			t.Errorf("pattern = %q, want FOO={{.foo}}", pattern)
		}
	})

	// Dest provided, pattern empty → default pattern
	t.Run("default pattern", func(t *testing.T) {
		input := "~/.env\n\n"
		var out bytes.Buffer
		dest, pattern, err := promptInjectTarget("api_key", nil, strings.NewReader(input), &out)
		if err != nil {
			t.Fatalf("promptInjectTarget: %v", err)
		}
		if dest != "~/.env" {
			t.Errorf("dest = %q, want ~/.env", dest)
		}
		want := "api_key: {{.api_key}}"
		if pattern != want {
			t.Errorf("pattern = %q, want %q", pattern, want)
		}
	})

	// Dest empty → skip entirely
	t.Run("skip", func(t *testing.T) {
		input := "\n"
		var out bytes.Buffer
		dest, pattern, err := promptInjectTarget("foo", nil, strings.NewReader(input), &out)
		if err != nil {
			t.Fatalf("promptInjectTarget: %v", err)
		}
		if dest != "" || pattern != "" {
			t.Errorf("expected empty dest+pattern, got %q/%q", dest, pattern)
		}
	})
}

// TestAddPackageEmptyName guards against panics / silent corruption when a
// caller passes an empty package name. The handler must return an error,
// not crash or write a garbage entry to config.
func TestAddPackageEmptyName(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	err := addPackage("", "", &out)
	if err == nil {
		t.Fatal("expected error for empty package name, got nil")
	}
	// Config must be unchanged after a rejected add.
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	for _, p := range cfg.Packages.Common {
		if p == "" {
			t.Error("empty string leaked into common packages")
		}
	}
}

// TestAddDotfileEmptyName exercises the original crash: addDotfile("") used to
// index name[0] without a length check, panicking with "index out of range".
func TestAddDotfileEmptyName(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	err := addDotfile("", "", &out)
	if err == nil {
		t.Fatal("expected error for empty dotfile name, got nil")
	}
	// The key assertion: no panic. We got here, so the guard works.
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	if len(cfg.Dotfiles.Templates) != 0 {
		t.Errorf("expected 0 templates, got %d", len(cfg.Dotfiles.Templates))
	}
}

// TestAddSecretEmptyName ensures an empty secret key is rejected before any
// config is loaded or written.
func TestAddSecretEmptyName(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	err := addSecret("", "", strings.NewReader("\n"), &out)
	if err == nil {
		t.Fatal("expected error for empty secret name, got nil")
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	if len(cfg.Secrets.Mappings) != 0 {
		t.Errorf("expected 0 mappings, got %d", len(cfg.Secrets.Mappings))
	}
}

// TestAddPackageProfile is the regression for session #76: profile targeting
// had no CLI path at all, so machine-specific packages could only be added
// by hand-editing YAML. 'nestor add package jq --profile work' must land in
// profiles.work.packages, never in the common list.
func TestAddPackageProfile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	appendProfilesSection(t, cfgPath, "work")
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addPackage("jq", "work", &out); err != nil {
		t.Fatalf("addPackage profile: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add: %v", err)
	}
	found := false
	for _, p := range cfg.Profiles["work"].Packages {
		if p == "jq" {
			found = true
		}
	}
	if !found {
		t.Errorf("jq not in profile work packages; config:\n%s", func() string { b, _ := os.ReadFile(cfgPath); return string(b) }())
	}
	for _, p := range cfg.Packages.Common {
		if p == "jq" {
			t.Error("jq leaked into common packages")
		}
	}

	// Duplicate: second add is a no-op with a profile-specific message.
	var dup bytes.Buffer
	if err := addPackage("jq", "work", &dup); err != nil {
		t.Fatalf("duplicate addPackage: %v", err)
	}
	if !strings.Contains(dup.String(), "already in profile work") {
		t.Errorf("expected duplicate message, got: %s", dup.String())
	}
}

// TestAddPackageUnknownProfile pins the early-error contract: an unknown
// profile must fail BEFORE anything is written (a typo must never create a
// config section the user did not declare).
func TestAddPackageUnknownProfile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	before, _ := os.ReadFile(cfgPath)
	var out bytes.Buffer
	err := addPackage("jq", "nope", &out)
	if err == nil {
		t.Fatal("expected error for unknown profile")
	}
	if !strings.Contains(err.Error(), "unknown profile") {
		t.Errorf("error should name the unknown profile, got: %v", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config file was modified despite unknown-profile error")
	}
}

// TestAddSecretProfile pins the profile branch of secret addition: the
// mapping must land in profiles.<name>.secrets with the prompted inject
// target, so 'up --profile' resolves it.
func TestAddSecretProfile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	appendProfilesSection(t, cfgPath, "work")
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	input := "~/.workrc\n{{ .github_token }}\n"
	var out bytes.Buffer
	if err := addSecret("ghp", "work", strings.NewReader(input), &out); err != nil {
		t.Fatalf("addSecret profile: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add: %v", err)
	}
	ms := cfg.Profiles["work"].SecretMappings
	if len(ms) != 1 || ms[0].Key != "ghp" {
		t.Fatalf("profile work secret mappings = %+v, want one ghp mapping", ms)
	}
	if dest, ok := ms[0].Inject["~/.workrc"]; !ok || dest != "{{ .github_token }}" {
		t.Errorf("inject = %v, want ~/.workrc -> {{ .github_token }}", ms[0].Inject)
	}
}

func appendProfilesSection(t *testing.T, path, name string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintf(f, "profiles:\n  %s:\n    packages: []\n", name)
}

// TestAddPackageProfileWarnsOnBaseDuplicate is the session #78 regression:
// 'nestor add package --profile X' deduped only against the PROFILE's own
// packages, so a package already in common got a redundant profile entry —
// harmless-looking, but it mis-files shared state as machine-specific.
// The add must warn and still write (explicit override is legitimate).
func TestAddPackageProfileWarnsOnBaseDuplicate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	appendProfilesSection(t, cfgPath, "work")
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addPackage("git", "work", &out); err != nil {
		t.Fatalf("addPackage profile: %v", err)
	}
	if !strings.Contains(out.String(), "already in common packages") {
		t.Errorf("expected base-duplicate warning, got: %s", out.String())
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add: %v", err)
	}
	prof := cfg.Profiles["work"]
	found := false
	for _, p := range prof.Packages {
		if p == "git" {
			found = true
		}
	}
	if !found {
		t.Errorf("git not added to profile work packages (override must still write): %v", prof.Packages)
	}
}

// TestAddDotfileProfileWarnsOnBaseOverride: a profile dotfile whose dest
// equals a base dest is a deliberate per-profile override — warn, still
// write, and the written config must still load (profile-vs-base is not
// the same-section duplicate validate rejects).
func TestAddDotfileProfileWarnsOnBaseOverride(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	appendProfilesSection(t, cfgPath, "work")

	// Base config carries the dest the profile is about to override.
	existing, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	existing.Dotfiles.Templates = append(existing.Dotfiles.Templates, config.Template{Src: ".bashrc.tmpl", Dest: "~/.bashrc"})
	if err := writeConfig(cfgPath, existing); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("export FOO=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "work", &out); err != nil {
		t.Fatalf("addDotfile profile: %v", err)
	}
	if !strings.Contains(out.String(), "overrides the base template") {
		t.Errorf("expected base-override warning, got: %s", out.String())
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add: %v", err)
	}
	prof := cfg.Profiles["work"]
	if len(prof.Dotfiles) != 1 || prof.Dotfiles[0].Dest != "~/.bashrc" {
		t.Errorf("profile work dotfiles = %+v, want one ~/.bashrc override", prof.Dotfiles)
	}
}

// TestAddSecretProfileWarnsOnBaseDuplicate: a profile secret whose key
// exists in the base config means the profile value resolves over the base
// one (and base inject targets receive it) — warn, still write.
func TestAddSecretProfileWarnsOnBaseDuplicate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	appendProfilesSection(t, cfgPath, "work")

	existing, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	existing.Secrets.Mappings = append(existing.Secrets.Mappings, config.Mapping{
		Key:    "ghp",
		Inject: map[string]string{"~/.baserc": "{{ .ghp }}"},
	})
	if err := writeConfig(cfgPath, existing); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	input := "~/.workrc\n{{ .ghp }}\n"
	var out bytes.Buffer
	if err := addSecret("ghp", "work", strings.NewReader(input), &out); err != nil {
		t.Fatalf("addSecret profile: %v", err)
	}
	if !strings.Contains(out.String(), "already declared in the base config") {
		t.Errorf("expected base-duplicate warning, got: %s", out.String())
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after add: %v", err)
	}
	ms := cfg.Profiles["work"].SecretMappings
	if len(ms) != 1 || ms[0].Key != "ghp" {
		t.Errorf("profile work secret mappings = %+v, want one ghp mapping", ms)
	}
}

// TestWriteConfigRoundTripIsParseable pins the durable config write: the
// rewritten config must land complete and parseable (temp+fsync+rename, not
// truncate-in-place), and no temp litter may survive the write.
func TestWriteConfigRoundTripIsParseable(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	existing, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	existing.Packages.Common = append(existing.Packages.Common, "jq")
	if err := writeConfig(cfgPath, existing); err != nil {
		t.Fatalf("writeConfig: %v", err)
	}

	reloaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload after write: %v", err)
	}
	found := false
	for _, p := range reloaded.Packages.Common {
		if p == "jq" {
			found = true
		}
	}
	if !found {
		t.Errorf("jq missing after rewrite: %v", reloaded.Packages.Common)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".nestor-write-") {
			t.Errorf("temp litter left behind: %s", e.Name())
		}
	}
}

// TestWriteConfigCreatesMissingConfigDir pins that the write helper creates
// the config's parent directory on a virgin machine (~/.config/nestor does
// not exist yet) — sync relied on this via its own MkdirAll before the write
// became shared.
func TestWriteConfigCreatesMissingConfigDir(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, ".config", "nestor", "nestor.yml")
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	cfg := &config.Config{Version: 1}
	if err := writeConfig(cfgPath, cfg); err != nil {
		t.Fatalf("writeConfig into missing dir: %v", err)
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("reload from freshly created dir: %v", err)
	}
}

// TestAddDotfileRefusesOtherUserTilde pins that "nestor add dotfile
// ~root/.bashrc" does not silently re-root the path at the CURRENT user's
// home (the pre-fix code did exactly that: filepath.Join(home, name[1:])
// turned "~root/.bashrc" into "$HOME/root/.bashrc"). The path must stay
// literal, so the existence check refuses it loudly and nothing is written.
func TestAddDotfileRefusesOtherUserTilde(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	// The trap file that made the old bug invisible: a decoy at
	// $HOME/root/.bashrc lets the wrong re-rooted Stat succeed.
	if err := os.MkdirAll(filepath.Join(dir, "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "root", ".bashrc"), []byte("decoy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	before, _ := os.ReadFile(cfgPath)
	var out bytes.Buffer
	err := addDotfile("~root/.bashrc", "", &out)
	if err == nil {
		t.Fatal("expected refusal for ~user/... path, got nil")
	}
	if !strings.Contains(err.Error(), "~user/... form") {
		t.Errorf("error should refuse the ~user/... form up front, got: %v", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config file was modified despite ~user/... refusal")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "dotfiles", ".bashrc.tmpl")); statErr == nil {
		t.Error("template materialized from the wrong (re-rooted) path")
	}
}

// TestPromptInjectTargetRefusesForeignTilde pins the session #110 contract:
// an inject dest the injector will refuse forever (~user/... form) must be
// refused at add time — the old code fossilized it in nestor.yml, and every
// later 'nestor up' failed on it (InjectAll refuses it at deploy time; probed
// before the fix). The refused prompt yields the empty dest/pattern the
// callers already treat as "skipped", so nothing is written.
func TestPromptInjectTargetRefusesForeignTilde(t *testing.T) {
	input := "~root/.bashrc\nAPI={{.api_key}}\n"
	var out bytes.Buffer
	dest, pattern, perr := promptInjectTarget("api_key", nil, strings.NewReader(input), &out)
	if perr == nil {
		t.Fatal("expected refusal error for ~user/... dest, got nil")
	}
	if dest != "" || pattern != "" {
		t.Fatalf("expected refused dest/pattern to be empty, got %q/%q", dest, pattern)
	}
	if !strings.Contains(out.String(), "refusing inject target") {
		t.Errorf("expected refusal message, got: %s", out.String())
	}
}

// TestAddSecretForeignTildeTargetNotRecorded pins the end-to-end damage
// contract: with the trap of a decoy file at $HOME/root/.bashrc (which made
// the old re-rooting bug invisible), 'nestor add secret' with a ~user/...
// dest must leave nestor.yml byte-for-byte unchanged and still loadable.
func TestAddSecretForeignTildeTargetNotRecorded(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	// Decoy: the old re-rooted Stat succeeded against $HOME/root/.bashrc.
	if err := os.MkdirAll(filepath.Join(dir, "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "root", ".bashrc"), []byte("decoy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	before, _ := os.ReadFile(cfgPath)
	input := "~root/.bashrc\nAPI={{.api_key}}\n"
	var out bytes.Buffer
	// The refusal is a loud abort: addSecret returns the error so the shell
	// shows it, and nothing reaches nestor.yml.
	err := addSecret("api_key", "", strings.NewReader(input), &out)
	if err == nil {
		t.Fatal("addSecret: expected refusal error for ~user/... inject target, got nil")
	}
	if !strings.Contains(err.Error(), "invalid inject target") {
		t.Errorf("addSecret error = %v, want an invalid inject target refusal", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config was modified despite refused inject target")
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("config no longer loads after refused add: %v", err)
	}
	if strings.Contains(out.String(), "added secret") {
		t.Errorf("add reported success despite refused target: %s", out.String())
	}
}

// TestPromptInjectTargetRefusesTildeWhenHomeUnavailable: with the home
// lookup failing, the injector refuses any tilde dest (ResolveHome) — add
// must apply the same rule instead of recording a target that bricks 'up'.
func TestPromptInjectTargetRefusesTildeWhenHomeUnavailable(t *testing.T) {
	orig := promptInjectHome
	promptInjectHome = func() string { return "" }
	defer func() { promptInjectHome = orig }()

	input := "~/.bashrc\nAPI={{.api_key}}\n"
	var out bytes.Buffer
	dest, pattern, perr := promptInjectTarget("api_key", nil, strings.NewReader(input), &out)
	if perr == nil {
		t.Fatal("expected refusal error when home is unavailable, got nil")
	}
	if dest != "" || pattern != "" {
		t.Fatalf("expected refused dest/pattern to be empty, got %q/%q", dest, pattern)
	}
	if !strings.Contains(out.String(), "home directory is unavailable") {
		t.Errorf("expected home-unavailable refusal, got: %s", out.String())
	}
}

// TestPromptInjectTargetAcceptsPlainAndTildePaths pins the untouched paths:
// plain and ~/... dests still pass validation (the guard must key on the
// defect, not reject the common shapes).
func TestPromptInjectTargetAcceptsPlainAndTildePaths(t *testing.T) {
	t.Run("tilde own home", func(t *testing.T) {
		orig := promptInjectHome
		promptInjectHome = func() string { return "/home/tester" }
		defer func() { promptInjectHome = orig }()
		var out bytes.Buffer
		dest, pattern, perr := promptInjectTarget("k", nil, strings.NewReader("~/.bashrc\n\n"), &out)
		if perr != nil {
			t.Fatalf("promptInjectTarget: %v", perr)
		}
		if dest != "~/.bashrc" || pattern != "k: {{.k}}" {
			t.Fatalf("dest/pattern = %q/%q, want ~/.bashrc + default pattern", dest, pattern)
		}
	})
	t.Run("plain absolute", func(t *testing.T) {
		var out bytes.Buffer
		dest, _, perr := promptInjectTarget("k", nil, strings.NewReader("/etc/motd\n\n"), &out)
		if perr != nil {
			t.Fatalf("promptInjectTarget: %v", perr)
		}
		if dest != "/etc/motd" {
			t.Fatalf("dest = %q, want /etc/motd", dest)
		}
	})
}

// TestPromptInjectTargetRefusesSelfInject: nestor's own config file is not a
// legal inject target — injecting into nestor.yml rewrites the config with a
// rendered secret line and bricks the next load. Refuse at add time, same
// contract as the #112 tilde rule.
func TestPromptInjectTargetRefusesSelfInject(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	input := "~/.config/nestor/nestor.yml\nTOK={{.tok}}\n"
	var out bytes.Buffer
	dest, pattern, perr := promptInjectTarget("tok", nil, strings.NewReader(input), &out)
	if perr == nil {
		t.Fatal("expected refusal error for self-inject dest, got nil")
	}
	if dest != "" || pattern != "" {
		t.Fatalf("expected refused dest/pattern to be empty, got %q/%q", dest, pattern)
	}
	if !strings.Contains(out.String(), "nestor's own config file") {
		t.Errorf("expected config-file refusal message, got: %s", out.String())
	}
}

// TestAddSecretSelfInjectTargetNotRecorded pins the end-to-end damage
// contract: 'nestor add secret' with nestor.yml itself as the dest must
// abort loudly and leave nestor.yml byte-for-byte unchanged and loadable.
func TestAddSecretSelfInjectTargetNotRecorded(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	before, _ := os.ReadFile(cfgPath)
	input := cfgPath + "\nTOK={{.tok}}\n"
	var out bytes.Buffer
	err := addSecret("tok", "", strings.NewReader(input), &out)
	if err == nil {
		t.Fatal("addSecret: expected refusal error for self-inject target, got nil")
	}
	if !strings.Contains(err.Error(), "invalid inject target") {
		t.Errorf("addSecret error = %v, want an invalid inject target refusal", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("nestor.yml was modified despite refused self-inject target")
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("config no longer loads after refused add: %v", err)
	}
	if strings.Contains(out.String(), "added secret") {
		t.Errorf("add reported success despite refused target: %s", out.String())
	}
}

// TestPromptInjectTargetRefusesManagedDotfileDest pins session #113's inject
// side: a dest a managed dotfile deploys over is refused at the prompt instead
// of fossilized in nestor.yml (the next deploy silently overwrites the value).
func TestPromptInjectTargetRefusesManagedDotfileDest(t *testing.T) {
	orig := promptInjectHome
	promptInjectHome = func() string { return "/home/tester" }
	defer func() { promptInjectHome = orig }()

	var out bytes.Buffer
	dest, pattern, perr := promptInjectTarget("tok", []string{"~/.bashrc"}, strings.NewReader("~/.bashrc\nTOK={{.tok}}\n"), &out)
	if perr == nil {
		t.Fatal("expected refusal error for managed-dotfile dest, got nil")
	}
	if dest != "" || pattern != "" {
		t.Fatalf("expected refused dest/pattern to be empty, got %q/%q", dest, pattern)
	}
	if !strings.Contains(out.String(), "managed dotfile destination") {
		t.Errorf("expected managed-dotfile refusal message, got: %s", out.String())
	}
}

// TestPromptInjectTargetDisjointDotfileDests pins the untouched path: a dest
// no managed template points at still passes (the guard must key on the
// collision, not reject everything).
func TestPromptInjectTargetDisjointDotfileDests(t *testing.T) {
	orig := promptInjectHome
	promptInjectHome = func() string { return "/home/tester" }
	defer func() { promptInjectHome = orig }()

	var out bytes.Buffer
	dest, _, perr := promptInjectTarget("tok", []string{"~/.bashrc", "~/.gitconfig"}, strings.NewReader("~/.zshrc\n\n"), &out)
	if perr != nil {
		t.Fatalf("promptInjectTarget: %v", perr)
	}
	if dest != "~/.zshrc" {
		t.Fatalf("dest = %q, want ~/.zshrc", dest)
	}
}

// TestAddDotfileRefusesInjectTargetDest pins session #113's dotfile side:
// 'nestor add dotfile' on a path a secret injects into must abort loudly,
// leave nestor.yml byte-for-byte unchanged, and NOT materialize the template.
func TestAddDotfileRefusesInjectTargetDest(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	content := `version: 1
packages:
  common: []
dotfiles:
  source: %s
  strategy: copy
  templates: []
secrets:
  provider: env
  mappings:
    - key: app_token
      inject:
        "%s": "token: {{.app_token}}"
shells:
  default: bash
`
	sourceDir := filepath.Join(dir, "dotfiles")
	body := fmt.Sprintf(content, sourceDir, "~/.config/app/conf")
	os.WriteFile(cfgPath, []byte(body), 0o644)

	// The source exists — it is the injected file itself, which is exactly
	// the mistake this guard catches.
	target := filepath.Join(dir, ".config", "app", "conf")
	os.MkdirAll(filepath.Dir(target), 0o755)
	os.WriteFile(target, []byte("token: secret\n"), 0o644)

	t.Setenv("HOME", dir)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	before, _ := os.ReadFile(cfgPath)
	var out bytes.Buffer
	if err := addDotfile(target, "", &out); err == nil {
		t.Fatal("addDotfile: expected refusal for inject-target dest, got nil")
	} else if !strings.Contains(err.Error(), "declared secret inject target") {
		t.Errorf("error = %v, want inject-target refusal", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config was modified despite refused dotfile dest")
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("config no longer loads after refused add: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sourceDir, "conf.tmpl")); !os.IsNotExist(err) {
		t.Error("template materialized despite refused dest")
	}
}

// TestAddDotfileRefusesSelfConfigDest: a dotfile whose dest is nestor's own
// config would have every deploy rewrite the config that drives it.
func TestAddDotfileRefusesSelfConfigDest(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	before, _ := os.ReadFile(cfgPath)
	var out bytes.Buffer
	if err := addDotfile(cfgPath, "", &out); err == nil {
		t.Fatal("addDotfile: expected refusal for self-config dest, got nil")
	} else if !strings.Contains(err.Error(), "nestor's own config file") {
		t.Errorf("error = %v, want config-file refusal", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config was modified despite refused dotfile dest")
	}
}

// TestAddDotfileDuplicateAbsoluteSpelling pins the expanded-shape dup rule at
// the add prompt: the base config declares ~/.bashrc, the user adds the
// absolute form of the same file. The raw `t.Dest == name` compare let the
// second entry in — the config then held two templates for one dest and both
// validate() and every 'nestor up' accepted it (last-deploy-wins).
func TestAddDotfileDuplicateAbsoluteSpelling(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("export FOO=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	// First add plants the tilde spelling, exactly like the live probe.
	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("first addDotfile: %v", err)
	}
	before, _ := os.ReadFile(cfgPath)

	// Second add: same file, absolute spelling.
	out.Reset()
	if err := addDotfile(filepath.Join(dir, ".bashrc"), "", &out); err != nil {
		t.Fatalf("absolute-spelling addDotfile: %v", err)
	}
	if !strings.Contains(out.String(), "already in config") {
		t.Errorf("expected duplicate message for absolute spelling, got: %s", out.String())
	}

	// Config byte-for-byte unchanged: no second entry, no template materialized.
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config file was modified despite duplicate-dest refusal")
	}
	if _, err := os.Stat(filepath.Join(dir, "dotfiles", ".bashrc.tmpl")); err == nil {
		// The first add materialized this; the second must NOT re-copy it.
		entries, _ := os.ReadDir(filepath.Join(dir, "dotfiles"))
		if len(entries) != 1 {
			t.Errorf("source dir = %d entries, want 1 (no new template on dup add)", len(entries))
		}
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after dup: %v", err)
	}
	if len(cfg.Dotfiles.Templates) != 1 {
		t.Errorf("expected 1 template after absolute-spelling dup add, got %d", len(cfg.Dotfiles.Templates))
	}
}

// TestAddDotfileProfileDuplicateAbsoluteSpelling pins the same rule inside a
// profile: a profile entry spelled with "~" refuses the absolute form of the
// same dest instead of writing a second profile template for one file.
func TestAddDotfileProfileDuplicateAbsoluteSpelling(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	appendProfilesSection(t, cfgPath, "work")
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, ".bashrc"), []byte("export FOO=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "work", &out); err != nil {
		t.Fatalf("first addDotfile (profile): %v", err)
	}
	before, _ := os.ReadFile(cfgPath)

	out.Reset()
	if err := addDotfile(filepath.Join(dir, ".bashrc"), "work", &out); err != nil {
		t.Fatalf("absolute-spelling profile addDotfile: %v", err)
	}
	if !strings.Contains(out.String(), "already in profile") {
		t.Errorf("expected profile duplicate message, got: %s", out.String())
	}

	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config file was modified despite profile duplicate-dest refusal")
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load after dup: %v", err)
	}
	if len(cfg.Profiles["work"].Dotfiles) != 1 {
		t.Errorf("profile work dotfiles = %d entries, want 1", len(cfg.Profiles["work"].Dotfiles))
	}
}

// TestAddDotfileRefusesTildeWhenHomeUnavailable pins the session #135
// contract: tilde dests resolve through pathutil.ResolveHome, so when the
// home lookup fails the add refuses up front. The pre-fix code did
// filepath.Join(home, name[1:]) with an empty home, which glued the dest to
// the filesystem root — "/.bashrc" — and captured that file's content into
// the source dir when it happened to exist (probed 2026-11-03 with the
// pre-fix binary: exit 0, /.bashrc copied to .bashrc.tmpl, dest: ~/.bashrc
// recorded). The config must stay byte-for-byte unchanged and nothing
// materialize.
func TestAddDotfileRefusesTildeWhenHomeUnavailable(t *testing.T) {
	// No root skip needed: the refusal fires inside ResolveHome BEFORE the
	// source Stat, so the root user's see-everywhere Stat never runs.
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	// Seam override: home lookup fails, exactly what an unset HOME yields.
	orig := addDotfileHome
	addDotfileHome = func() string { return "" }
	defer func() { addDotfileHome = orig }()

	before, _ := os.ReadFile(cfgPath)
	var out bytes.Buffer
	err := addDotfile("~/.bashrc", "", &out)
	if err == nil {
		t.Fatal("expected refusal for tilde dest with unavailable home, got nil")
	}
	if !strings.Contains(err.Error(), "home directory is unavailable") {
		t.Errorf("error should refuse the tilde dest on the unavailable home, got: %v", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config file was modified despite the home-unavailable refusal")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "dotfiles", ".bashrc.tmpl")); statErr == nil {
		t.Error("template materialized despite the home-unavailable refusal")
	}
}

// TestAddDotfileTildeResolvesAgainstOverriddenHome pins the happy-path side
// of the ResolveHome switch: with the seam reporting a known home, "~/.bashrc"
// resolves there and the add captures THAT file — not a path glued from an
// empty or guessed home.
func TestAddDotfileTildeResolvesAgainstOverriddenHome(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	home := filepath.Join(dir, "myhome")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("export REAL=home\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := addDotfileHome
	addDotfileHome = func() string { return home }
	defer func() { addDotfileHome = orig }()

	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("add dotfile failed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "dotfiles", ".bashrc.tmpl"))
	if err != nil {
		t.Fatalf("template not materialized from the overridden home: %v", err)
	}
	if string(data) != "export REAL=home\n" {
		t.Errorf("template captured wrong content, got: %q", string(data))
	}
}

// TestAddDotfileRefusesUnresolvableInjectTarget pins the 2026-11-04 fix's
// end-to-end shape: with the home lookup failing, the config declares
// "~/.config/app/conf" as an inject target and the user adds that same file
// spelled absolutely. The guard must refuse — it cannot prove the dest is
// NOT the target — instead of silently missing the collision (the old code
// discarded the seam's home for a raw lookup and canonicalized the tilde
// target against the cwd, so the add sailed through and fossilized a mapping
// every later deploy overwrites).
func TestAddDotfileRefusesUnresolvableInjectTarget(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	content := `version: 1
packages:
  common: []
dotfiles:
  strategy: copy
  templates: []
secrets:
  provider: env
  mappings:
    - key: app_token
      inject:
        "~/.config/app/conf": "token: {{.app_token}}"
shells:
  default: bash
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// The dest exists as a real file: the source-existence check must not be
	// what stops the add — the unresolvable-comparison refusal is.
	target := filepath.Join(dir, "real-conf")
	if err := os.WriteFile(target, []byte("token: secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	// Seam override: home lookup fails, exactly what an unset HOME yields.
	orig := addDotfileHome
	addDotfileHome = func() string { return "" }
	defer func() { addDotfileHome = orig }()

	before, _ := os.ReadFile(cfgPath)
	var out bytes.Buffer
	err := addDotfile(target, "", &out)
	if err == nil {
		t.Fatal("addDotfile: expected refusal when the declared inject target cannot be resolved, got nil")
	}
	if !strings.Contains(err.Error(), "cannot compare dest with declared inject target") {
		t.Errorf("error = %v, want an unresolvable-target refusal", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Error("config was modified despite the unresolvable-target refusal")
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatalf("config no longer loads after refused add: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "real-conf.tmpl")); !os.IsNotExist(err) {
		t.Error("template materialized despite the unresolvable-target refusal")
	}
}

// TestCollidesWithInjectTarget pins the helper's contract: tilde targets
// compare against the real home, a target the home cannot resolve is an
// error (never a silent miss), and disjoint dests stay accepted.
func TestCollidesWithInjectTarget(t *testing.T) {
	t.Run("absolute pair collides", func(t *testing.T) {
		collides, err := collidesWithInjectTarget("/home/u/.bashrc", []string{"/home/u/./.bashrc"}, "/home/u")
		if err != nil || !collides {
			t.Fatalf("collides=%v err=%v, want true/nil", collides, err)
		}
	})
	t.Run("tilde target vs absolute spelling collides", func(t *testing.T) {
		collides, err := collidesWithInjectTarget("/home/u/.bashrc", []string{"~/.bashrc"}, "/home/u")
		if err != nil || !collides {
			t.Fatalf("collides=%v err=%v, want true/nil", collides, err)
		}
	})
	t.Run("unresolvable tilde target errors", func(t *testing.T) {
		_, err := collidesWithInjectTarget("/etc/motd", []string{"~/.bashrc"}, "")
		if err == nil {
			t.Fatal("expected error for unresolvable tilde target with empty home, got nil")
		}
		if !strings.Contains(err.Error(), "cannot compare dest with declared inject target") {
			t.Errorf("error = %v, want the cannot-compare refusal", err)
		}
	})
	t.Run("disjoint dests pass", func(t *testing.T) {
		collides, err := collidesWithInjectTarget("/etc/motd", []string{"~/.bashrc"}, "/home/u")
		if err != nil || collides {
			t.Fatalf("collides=%v err=%v, want false/nil", collides, err)
		}
	})
}

// TestPromptInjectTargetRefusesUnresolvableDotfileDest pins the prompt side:
// with the home lookup failing, a declared "~" dotfile dest cannot be compared
// against the typed dest, so the prompt refuses instead of silently accepting
// an inject target the guard could not check.
func TestPromptInjectTargetRefusesUnresolvableDotfileDest(t *testing.T) {
	orig := promptInjectHome
	promptInjectHome = func() string { return "" }
	defer func() { promptInjectHome = orig }()

	var out bytes.Buffer
	dest, pattern, perr := promptInjectTarget("tok", []string{"~/.bashrc"}, strings.NewReader("/etc/motd\nTOK={{.tok}}\n"), &out)
	if perr == nil {
		t.Fatal("expected refusal when the declared dotfile dest cannot be resolved, got nil")
	}
	if dest != "" || pattern != "" {
		t.Fatalf("expected refused dest/pattern to be empty, got %q/%q", dest, pattern)
	}
	if !strings.Contains(out.String(), "cannot compare") || !strings.Contains(out.String(), "~/.bashrc") {
		t.Errorf("expected unresolvable-dest refusal naming the target, got: %s", out.String())
	}
}

// TestAddDotfileSameBasenameGetsOwnTemplate pins the 2026-11-12 fix: two
// files sharing a basename (~/.config/git/config, ~/.ssh/config) both wanted
// config.tmpl, the second add "kept existing template" and recorded its dest
// against the FIRST file's template, so the next deploy wrote git's config
// over ~/.ssh/config. The second add must get its own template carrying its
// own content, and a re-add of it must reuse that template, not mint a third.
func TestAddDotfileSameBasenameGetsOwnTemplate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	gitCfg := filepath.Join(dir, ".config", "git", "config")
	sshCfg := filepath.Join(dir, ".ssh", "config")
	for p, body := range map[string]string{gitCfg: "[user]\n  name = me\n", sshCfg: "Host github.com\n  User git\n"} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addDotfile("~/.config/git/config", "", &out); err != nil {
		t.Fatalf("add git config: %v", err)
	}
	if err := addDotfile("~/.ssh/config", "", &out); err != nil {
		t.Fatalf("add ssh config: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	if len(cfg.Dotfiles.Templates) != 2 {
		t.Fatalf("expected 2 templates, got %d: %+v", len(cfg.Dotfiles.Templates), cfg.Dotfiles.Templates)
	}
	srcFor := map[string]string{}
	for _, tp := range cfg.Dotfiles.Templates {
		srcFor[tp.Dest] = tp.Src
	}
	if srcFor["~/.config/git/config"] == srcFor["~/.ssh/config"] {
		t.Fatalf("both dests share src %q — the ssh deploy would write git's config", srcFor["~/.ssh/config"])
	}
	sshTmpl, err := os.ReadFile(filepath.Join(dir, "dotfiles", srcFor["~/.ssh/config"]))
	if err != nil {
		t.Fatalf("ssh template not materialized: %v", err)
	}
	if string(sshTmpl) != "Host github.com\n  User git\n" {
		t.Errorf("ssh template carries the wrong content: %q", sshTmpl)
	}
	gitTmpl, err := os.ReadFile(filepath.Join(dir, "dotfiles", srcFor["~/.config/git/config"]))
	if err != nil {
		t.Fatal(err)
	}
	if string(gitTmpl) != "[user]\n  name = me\n" {
		t.Errorf("git template was touched: %q", gitTmpl)
	}

	// Re-adding the ssh config is a no-op on the existing entry: same src,
	// no third template minted.
	before, _ := os.ReadFile(cfgPath)
	out.Reset()
	if err := addDotfile("~/.ssh/config", "", &out); err != nil {
		t.Fatalf("re-add ssh config: %v", err)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(before) != string(after) {
		t.Errorf("re-add rewrote the config:\n%s", after)
	}
	if !strings.Contains(out.String(), "already in config") {
		t.Errorf("expected already-in-config message, got: %s", out.String())
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "dotfiles", "config-*.tmpl")); len(matches) != 1 {
		t.Errorf("expected exactly one renamed template, got %v", matches)
	}
}

// TestAddDotfileSkipsOrphanTemplateName pins the orphan rule: an unclaimed
// <base>-N.tmpl already on disk has unknown content, so the renamed template
// must not adopt it.
func TestAddDotfileSkipsOrphanTemplateName(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeTestConfig(t, cfgPath)
	t.Setenv("HOME", dir)
	gitCfg := filepath.Join(dir, ".config", "git", "config")
	sshCfg := filepath.Join(dir, ".ssh", "config")
	for p, body := range map[string]string{gitCfg: "git\n", sshCfg: "ssh\n", filepath.Join(dir, "dotfiles", "config-2.tmpl"): "orphan\n"} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	var out bytes.Buffer
	if err := addDotfile("~/.config/git/config", "", &out); err != nil {
		t.Fatal(err)
	}
	if err := addDotfile("~/.ssh/config", "", &out); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var sshSrc string
	for _, tp := range cfg.Dotfiles.Templates {
		if tp.Dest == "~/.ssh/config" {
			sshSrc = tp.Src
		}
	}
	if sshSrc != "config-3.tmpl" {
		t.Fatalf("ssh src = %q, want config-3.tmpl (config-2.tmpl is an orphan)", sshSrc)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "dotfiles", "config-2.tmpl")); string(b) != "orphan\n" {
		t.Errorf("orphan template was modified: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "dotfiles", "config-3.tmpl")); string(b) != "ssh\n" {
		t.Errorf("ssh template content = %q", b)
	}
}

// setupAddKindTest pins HOME and the config to a temp dir with an empty
// dotfiles source, so 'add' then 'up' run against nothing but the fixture.
func setupAddKindTest(t *testing.T) (home, cfgPath string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("SHELL", "/bin/bash")
	cfgPath = filepath.Join(home, "nestor.yml")
	content := "version: 1\ndotfiles:\n  source: " + filepath.Join(home, "dotfiles") + "\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = "" })
	return home, cfgPath
}

// TestAddDotfileTemplateSyntaxCapturedPlain pins the 2026-11-23 fix: add
// recorded every dotfile as <name>.tmpl, so a .bashrc alias using docker's
// --format '{{.Names}}' was rendered by 'up' and failed with "nil data; no
// entry for key", and the file never deployed. Such a file is now captured
// under its own name and copied byte for byte. A file whose own name ends
// in .tmpl gets .literal, or deploy would still render it.
func TestAddDotfileTemplateSyntaxCapturedPlain(t *testing.T) {
	home, cfgPath := setupAddKindTest(t)
	bashrc := "alias dps='docker ps --format \"{{.Names}}\"'\n"
	vimTmpl := "\" folds {{{\nset nu\n\" }}}\n"
	files := map[string]string{".bashrc": bashrc, "notes.tmpl": vimTmpl}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	for _, dest := range []string{"~/.bashrc", "~/notes.tmpl"} {
		if err := addDotfile(dest, "", &out); err != nil {
			t.Fatalf("add %s: %v", dest, err)
		}
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]string{"~/.bashrc": ".bashrc", "~/notes.tmpl": "notes.tmpl.literal"}
	if len(cfg.Dotfiles.Templates) != len(want) {
		t.Fatalf("templates = %+v", cfg.Dotfiles.Templates)
	}
	for _, tm := range cfg.Dotfiles.Templates {
		if want[tm.Dest] != tm.Src {
			t.Errorf("%s recorded on src %q, want %q (a plain copy)", tm.Dest, tm.Src, want[tm.Dest])
		}
	}
	for name := range files {
		if err := os.Remove(filepath.Join(home, name)); err != nil {
			t.Fatal(err)
		}
	}

	var upOut bytes.Buffer
	if err := runUpOut(context.Background(), &upOut); err != nil {
		t.Fatalf("up: %v", err)
	}
	if !strings.Contains(upOut.String(), "2 deployed, 0 failed") {
		t.Fatalf("up did not deploy both captured files:\n%s", upOut.String())
	}
	for name, body := range files {
		got, err := os.ReadFile(filepath.Join(home, name))
		if err != nil || string(got) != body {
			t.Errorf("%s after up: got %q, err %v; want the original bytes %q", name, got, err, body)
		}
	}
}

// TestAddDotfileReAddKeepsRecordedTemplate covers the untouched path: a dest
// already recorded on <base>.tmpl keeps that src on a re-add even when its
// content has template syntax (the user's working copy, possibly a real
// template), and no plain copy is left behind as an orphan.
func TestAddDotfileReAddKeepsRecordedTemplate(t *testing.T) {
	home, cfgPath := setupAddKindTest(t)
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("export A=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("export H={{ home }}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := addDotfile("~/.bashrc", "", &out); err != nil {
		t.Fatalf("re-add: %v", err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("re-add changed the config:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if !strings.Contains(string(after), "src: .bashrc.tmpl") {
		t.Errorf("re-add lost the recorded .tmpl src:\n%s", after)
	}
	if _, err := os.Lstat(filepath.Join(home, "dotfiles", ".bashrc")); !os.IsNotExist(err) {
		t.Errorf("re-add left a plain orphan copy (lstat err %v)", err)
	}
}

// TestAddDotfileRecordsPortableDest pins the 2026-11-25 fix: add wrote the
// dest exactly as typed, so a relative ".vimrc" became dest ".vimrc" and
// 'up' run from another directory deployed it there instead of into HOME,
// and an absolute path under HOME pinned the entry to this machine's home.
// Paths under HOME are now recorded as ~/<rel>, others as clean absolutes.
func TestAddDotfileRecordsPortableDest(t *testing.T) {
	home, cfgPath := setupAddKindTest(t)
	outside := t.TempDir()
	files := map[string]string{
		filepath.Join(home, ".bashrc"):          "alias ll=ls\n",
		filepath.Join(home, ".config/git/conf"): "[user]\n",
		filepath.Join(home, ".vimrc"):           "set nu\n",
		filepath.Join(outside, "motd"):          "hello\n",
	}
	for p, body := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.Chdir(home); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	for _, arg := range []string{
		filepath.Join(home, ".bashrc"),      // absolute under HOME
		".config/git/conf",                  // relative under HOME
		"./.vimrc",                          // ./-spelled relative
		filepath.Join(outside, ".", "motd"), // absolute outside HOME, unclean
	} {
		if err := addDotfile(arg, "", &out); err != nil {
			t.Fatalf("add %s: %v", arg, err)
		}
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	var got []string
	for _, tm := range cfg.Dotfiles.Templates {
		got = append(got, tm.Dest)
	}
	want := []string{"~/.bashrc", "~/.config/git/conf", "~/.vimrc", filepath.Join(outside, "motd")}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("recorded dests = %q, want %q", got, want)
	}
	raw, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "dest: "+home) {
		t.Errorf("config pins this machine's home:\n%s", raw)
	}

	// Deploy from an unrelated directory: everything lands where it came
	// from, and nothing lands in the cwd.
	for p := range files {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	elsewhere := t.TempDir()
	if err := os.Chdir(elsewhere); err != nil {
		t.Fatal(err)
	}
	var upOut bytes.Buffer
	if err := runUpOut(context.Background(), &upOut); err != nil {
		t.Fatalf("up: %v", err)
	}
	for p, body := range files {
		b, err := os.ReadFile(p)
		if err != nil || string(b) != body {
			t.Errorf("%s after up = %q, %v; want %q\n%s", p, b, err, body, upOut.String())
		}
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("up deployed into the cwd: %v", entries)
	}
}

// TestAddDotfileTildeDestKeptAsTyped pins the untouched path: a dest the
// user already spelled with ~ is recorded exactly as typed.
func TestAddDotfileTildeDestKeptAsTyped(t *testing.T) {
	home, cfgPath := setupAddKindTest(t)
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := addDotfile("~/./.zshrc", "", &out); err != nil {
		t.Fatalf("add: %v", err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.Dotfiles.Templates) != 1 || cfg.Dotfiles.Templates[0].Dest != "~/./.zshrc" {
		t.Errorf("templates = %+v, want dest kept as ~/./.zshrc", cfg.Dotfiles.Templates)
	}
}

// TestAddDotfileRefusesPathResolutionFailure pins the add boundary: if a
// relative source cannot be made absolute, add must abort before it copies a
// template or records a cwd-dependent destination.
func TestAddDotfileRefusesPathResolutionFailure(t *testing.T) {
	withHomeCwd := func(t *testing.T, home string) {
		t.Helper()
		oldWD, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chdir(oldWD); err != nil {
				t.Errorf("restore working directory: %v", err)
			}
		})
		if err := os.Chdir(home); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("resolution failure refuses without side effects", func(t *testing.T) {
		home, cfgPath := setupAddKindTest(t)
		if err := os.WriteFile(filepath.Join(home, "settings"), []byte("set number\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		withHomeCwd(t, home)

		before, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		oldAbs := addDotfileAbs
		addDotfileAbs = func(string) (string, error) {
			return "", errors.New("working directory is unavailable")
		}
		t.Cleanup(func() { addDotfileAbs = oldAbs })

		var out bytes.Buffer
		err = addDotfile("settings", "", &out)
		if err == nil || !strings.Contains(err.Error(), "resolve source path") {
			t.Fatalf("addDotfile error = %v, want path-resolution refusal", err)
		}
		after, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("config changed after path-resolution refusal:\n%s", after)
		}
		if _, err := os.Stat(filepath.Join(home, "dotfiles")); !os.IsNotExist(err) {
			t.Errorf("dotfiles source dir exists after refusal (stat err %v)", err)
		}
	})

	t.Run("normal relative source remains portable", func(t *testing.T) {
		home, cfgPath := setupAddKindTest(t)
		if err := os.WriteFile(filepath.Join(home, "settings"), []byte("set number\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		withHomeCwd(t, home)

		var out bytes.Buffer
		if err := addDotfile("settings", "", &out); err != nil {
			t.Fatalf("addDotfile: %v", err)
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Dotfiles.Templates) != 1 || cfg.Dotfiles.Templates[0].Dest != "~/settings" {
			t.Fatalf("templates = %+v, want one portable ~/settings dest", cfg.Dotfiles.Templates)
		}
		captured, err := os.ReadFile(filepath.Join(home, "dotfiles", cfg.Dotfiles.Templates[0].Src))
		if err != nil || string(captured) != "set number\n" {
			t.Errorf("captured source = %q, %v; want original bytes", captured, err)
		}
	})
}
