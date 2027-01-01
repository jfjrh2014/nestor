package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsCheckUncreatableDotDotTargetIsIssue(t *testing.T) {
	const key = "NESTOR_CHECK_DOTDOT_TARGET_KEY"
	t.Setenv(key, "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")

	// filepath.Dir cleans the parent to dir, so the injector will not create
	// the missing component required to resolve this raw path through "..".
	brokenParent := filepath.Join(dir, "missing")
	brokenTarget := brokenParent + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "broken.conf"

	// Here MkdirAll's cleaned parent is created, which also creates the
	// component needed before "..". This remains a valid control target.
	controlTarget := filepath.Join(dir, "created", "nested") + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "nested" + string(os.PathSeparator) + "control.conf"

	config := fmt.Sprintf("version: 1\nsecrets:\n  provider: env\n  mappings:\n    - key: %s\n      inject:\n        %q: \"broken={{.%s}}\"\n        %q: \"control={{.%s}}\"\n", key, brokenTarget, key, controlTarget, key)
	writeFile(t, cfgPath, config)
	configBefore, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	checkOut := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, checkOut); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, checkOut.String())
	}
	checkBody := checkOut.String()
	wantBrokenIssue := brokenTarget + ": cannot create target parent:"
	if !strings.Contains(checkBody, "issue(s) found") || strings.Contains(checkBody, "all secrets reachable") || strings.Contains(checkBody, brokenTarget+" (will be created)") || !strings.Contains(checkBody, wantBrokenIssue) {
		t.Errorf("unresolvable missing/.. target was reported ready:\n%s", checkBody)
	}
	if !strings.Contains(checkBody, controlTarget+" (will be created)") {
		t.Fatalf("creatable control path was rejected:\n%s", checkBody)
	}
	if _, err := os.Lstat(brokenParent); !os.IsNotExist(err) {
		t.Fatalf("check created broken-path component: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "created")); !os.IsNotExist(err) {
		t.Fatalf("check created control parent: %v", err)
	}

	injectOut := &bytes.Buffer{}
	if code := runSecretsInjectForTest(t, cfgPath, injectOut); code != 0 {
		t.Fatalf("inject returned command error: %d\n%s", code, injectOut.String())
	}
	if !strings.Contains(injectOut.String(), "1 injected, 1 failed") {
		t.Fatalf("inject did not distinguish broken and control targets:\n%s", injectOut.String())
	}
	if _, err := os.Lstat(brokenTarget); !os.IsNotExist(err) {
		t.Errorf("inject created broken target: %v", err)
	}
	if _, err := os.Lstat(brokenParent); !os.IsNotExist(err) {
		t.Errorf("inject created broken-path component: %v", err)
	}
	got, err := os.ReadFile(controlTarget)
	if err != nil || string(got) != "control=present\n" {
		t.Errorf("inject control = %q, %v; want %q", got, err, "control=present\n")
	}
	configAfter, err := os.ReadFile(cfgPath)
	if err != nil || !bytes.Equal(configAfter, configBefore) {
		t.Errorf("config changed: bytes=%q err=%v", configAfter, err)
	}
}

func TestSecretsCheckUncreatableDotDotTargetThroughSymlinkIsIssue(t *testing.T) {
	const key = "NESTOR_CHECK_DOTDOT_SYMLINK_KEY"
	t.Setenv(key, "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")

	otherSub := filepath.Join(dir, "other", "sub")
	if err := os.MkdirAll(otherSub, 0o755); err != nil {
		t.Fatal(err)
	}
	redirect := filepath.Join(dir, "redirect")
	if err := os.Symlink(otherSub, redirect); err != nil {
		t.Fatal(err)
	}
	brokenTarget := redirect + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "missing" + string(os.PathSeparator) + "broken.conf"
	brokenActualParent := filepath.Join(dir, "other", "missing")

	// This link resolves inside dir, so the raw ".." and cleaned parent agree.
	sameDir := filepath.Join(dir, "same")
	if err := os.Mkdir(sameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sameLink := filepath.Join(dir, "same-link")
	if err := os.Symlink(sameDir, sameLink); err != nil {
		t.Fatal(err)
	}
	controlTarget := sameLink + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "control.conf"

	config := fmt.Sprintf("version: 1\nsecrets:\n  provider: env\n  mappings:\n    - key: %s\n      inject:\n        %q: \"broken={{.%s}}\"\n        %q: \"control={{.%s}}\"\n", key, brokenTarget, key, controlTarget, key)
	writeFile(t, cfgPath, config)
	configBefore, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	checkOut := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, checkOut); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, checkOut.String())
	}
	checkBody := checkOut.String()
	wantBrokenIssue := brokenTarget + ": cannot create target parent:"
	if !strings.Contains(checkBody, "issue(s) found") || strings.Contains(checkBody, "all secrets reachable") || strings.Contains(checkBody, brokenTarget+" (will be created)") || !strings.Contains(checkBody, wantBrokenIssue) {
		t.Errorf("symlink/.. target with a missing raw parent was reported ready:\n%s", checkBody)
	}
	if !strings.Contains(checkBody, controlTarget+" (will be created)") {
		t.Fatalf("creatable symlink/.. control was rejected:\n%s", checkBody)
	}
	if _, err := os.Lstat(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Errorf("check created the cleaned-but-not-raw parent: %v", err)
	}
	if _, err := os.Lstat(brokenActualParent); !os.IsNotExist(err) {
		t.Errorf("check created the raw target parent: %v", err)
	}

	injectOut := &bytes.Buffer{}
	if code := runSecretsInjectForTest(t, cfgPath, injectOut); code != 0 {
		t.Fatalf("inject returned command error: %d\n%s", code, injectOut.String())
	}
	if !strings.Contains(injectOut.String(), "1 injected, 1 failed") {
		t.Fatalf("inject did not distinguish broken and control targets:\n%s", injectOut.String())
	}
	if _, err := os.Lstat(brokenTarget); !os.IsNotExist(err) {
		t.Errorf("inject created broken target: %v", err)
	}
	if _, err := os.Lstat(brokenActualParent); !os.IsNotExist(err) {
		t.Errorf("inject created the wrong raw parent: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "control.conf"))
	if err != nil || string(got) != "control=present\n" {
		t.Errorf("inject control = %q, %v; want %q", got, err, "control=present\n")
	}
	configAfter, err := os.ReadFile(cfgPath)
	if err != nil || !bytes.Equal(configAfter, configBefore) {
		t.Errorf("config changed: bytes=%q err=%v", configAfter, err)
	}
}
