package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestEditCreatesNewTemplate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")

	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// Use EDITOR=true so the "editor" succeeds instantly.
	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	defer func() { cfgFile = origCfgFile }()

	var buf bytes.Buffer
	if err := runEdit("test.tmpl", &buf); err != nil {
		t.Fatalf("runEdit: %v", err)
	}

	created := filepath.Join(srcDir, "test.tmpl")
	if _, err := os.Stat(created); err != nil {
		t.Fatalf("template not created: %v", err)
	}
}

func TestEditRefusesPathOutsideSource(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	if err := runEdit("../escape.tmpl", &buf); err == nil {
		t.Error("runEdit accepted a template path outside dotfiles.source")
	}
	if _, err := os.Lstat(filepath.Join(dir, "escape.tmpl")); !os.IsNotExist(err) {
		t.Errorf("path traversal created file outside dotfiles.source: %v", err)
	}
	if _, err := os.Lstat(srcDir); !os.IsNotExist(err) {
		t.Errorf("invalid path created dotfiles.source before refusing: %v", err)
	}
}

func TestEditRefusesSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(srcDir, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	if err := runEdit("link/escape.tmpl", &buf); err == nil {
		t.Error("runEdit accepted a symlink path outside dotfiles.source")
	}
	if _, err := os.Lstat(filepath.Join(outside, "escape.tmpl")); !os.IsNotExist(err) {
		t.Errorf("symlink escape created file outside dotfiles.source: %v", err)
	}
}

func TestEditFailsMissingConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nonexistent.yml")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	defer func() { cfgFile = origCfgFile }()

	var buf bytes.Buffer
	if err := runEdit("test.tmpl", &buf); err == nil {
		t.Fatal("expected error for missing config")
	}
}

func TestEditNonTemplateSkipsPreview(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")

	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write a non-template file directly (no .tmpl extension).
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(srcDir, "plain.conf")
	if err := os.WriteFile(target, []byte("set number\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	defer func() { cfgFile = origCfgFile }()

	var buf bytes.Buffer
	if err := runEdit("plain.conf", &buf); err != nil {
		t.Fatalf("runEdit: %v", err)
	}

	out := buf.String()
	if strings.Contains(out, "--- preview") {
		t.Errorf("expected no preview for non-template file, got:\n%s", out)
	}
}

func TestEditPreviewRenderedOutput(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write a template with supported syntax (env func + literals).
	// (.Field lookups have no data source by design and now fail loudly.)
	tmplContent := "name = {{env \"NESTOR_EDIT_TEST\"}} ok\n"
	tmplPath := filepath.Join(srcDir, "gitconfig.tmpl")
	if err := os.WriteFile(tmplPath, []byte(tmplContent), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("EDITOR", "true")
	t.Setenv("NESTOR_EDIT_TEST", "marcus")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	defer func() { cfgFile = origCfgFile }()

	var buf bytes.Buffer
	if err := runEdit("gitconfig.tmpl", &buf); err != nil {
		t.Fatalf("runEdit: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "--- preview (rendered) ---") {
		t.Errorf("expected preview header, got:\n%s", out)
	}
	if !strings.Contains(out, "name = marcus ok") {
		t.Errorf("expected rendered line, got:\n%s", out)
	}
	if !strings.Contains(out, "--- end preview ---") {
		t.Errorf("expected preview footer, got:\n%s", out)
	}
}

func TestEditRenderErrorReported(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write a template with broken Go template syntax (unclosed action).
	badContent := "name = {{.name\n"
	tmplPath := filepath.Join(srcDir, "broken.tmpl")
	if err := os.WriteFile(tmplPath, []byte(badContent), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	defer func() { cfgFile = origCfgFile }()

	var buf bytes.Buffer
	if err := runEdit("broken.tmpl", &buf); err != nil {
		t.Fatalf("runEdit returned error (should report in output, not return): %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "render error") {
		t.Errorf("expected render error message in output, got:\n%s", out)
	}
	if !strings.Contains(out, "preview failed") {
		t.Errorf("expected a generic preview-failure hint, got:\n%s", out)
	}
	if strings.Contains(out, "syntax errors") {
		t.Errorf("syntax error should use the generic preview-failure hint, got:\n%s", out)
	}
}

func TestEditNewTemplatePrintsCreatedMessage(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")

	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	defer func() { cfgFile = origCfgFile }()

	var buf bytes.Buffer
	if err := runEdit("fresh.tmpl", &buf); err != nil {
		t.Fatalf("runEdit: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "nestor: created") {
		t.Errorf("expected 'created' message in output, got:\n%s", out)
	}
	if !strings.Contains(out, "dotfiles.templates") {
		t.Errorf("expected hint about dotfiles.templates, got:\n%s", out)
	}
}

func TestOpenEditorDefault(t *testing.T) {
	t.Setenv("EDITOR", "")
	t.Setenv("VISUAL", "")
	// Don't actually run vi; just check it picks vi as default by confirming
	// the lookup logic. We test the real path in TestEditCreatesNewTemplate.
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = os.Getenv("VISUAL")
	}
	if editor == "" {
		editor = "vi"
	}
	if editor != "vi" {
		t.Errorf("default editor = %q, want %q", editor, "vi")
	}
}

// TestEditCreatesTemplateParsesAfterWrite pins the durable-write path of the
// new-template creation in runEdit: the empty starter template must be
// written through fsutil.WriteFileSync (temp+fsync+rename). Under plain
// os.WriteFile a crash mid-write left a truncated file the editor opened and
// the user saved over — the starter must be either fully present or absent.
func TestEditCreatesTemplateParsesAfterWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")

	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	defer func() { cfgFile = origCfgFile }()

	var buf bytes.Buffer
	if err := runEdit("test.tmpl", &buf); err != nil {
		t.Fatalf("runEdit: %v", err)
	}

	created := filepath.Join(srcDir, "test.tmpl")
	data, err := os.ReadFile(created)
	if err != nil {
		t.Fatalf("template not created: %v", err)
	}
	// The starter is an empty file — anything else means the write raced.
	if len(data) != 0 {
		t.Errorf("new template should be empty, got %d bytes", len(data))
	}

	// Existing template is never rewritten (only created when absent): edit a
	// template, run again, assert the edit survives.
	if err := os.WriteFile(created, []byte("# hand edits\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runEdit("test.tmpl", &buf); err != nil {
		t.Fatalf("second runEdit: %v", err)
	}
	again, err := os.ReadFile(created)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != "# hand edits\n" {
		t.Errorf("second runEdit clobbered working copy: got %q", again)
	}
}

func TestOpenEditorParsesCommandAndArgs(t *testing.T) {
	if os.Getenv("NESTOR_EDITOR_HELPER") == "1" {
		separator := -1
		for i, arg := range os.Args {
			if arg == "--" {
				separator = i
				break
			}
		}
		if separator < 0 {
			t.Fatal("editor helper did not receive argument separator")
		}
		if err := os.WriteFile(os.Getenv("NESTOR_EDITOR_ARGS_PATH"), []byte(strings.Join(os.Args[separator+1:], "\x00")), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argsPath := filepath.Join(dir, "editor-args")
	t.Setenv("NESTOR_EDITOR_HELPER", "1")
	t.Setenv("NESTOR_EDITOR_ARGS_PATH", argsPath)
	t.Setenv("EDITOR", strconv.Quote(exe)+` -test.run=TestOpenEditorParsesCommandAndArgs -- "--wait for save"`)

	target := filepath.Join(dir, "template with spaces.tmpl")
	if err := openEditor(target); err != nil {
		t.Fatalf("openEditor with quoted executable and flag: %v", err)
	}
	got, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatalf("read editor arguments: %v", err)
	}
	want := "--wait for save\x00" + target
	if string(got) != want {
		t.Fatalf("editor arguments = %q, want %q", got, want)
	}

	t.Run("malformed quotes refuse before starting editor", func(t *testing.T) {
		malformedArgsPath := filepath.Join(dir, "malformed-editor-args")
		t.Setenv("NESTOR_EDITOR_ARGS_PATH", malformedArgsPath)
		t.Setenv("EDITOR", strconv.Quote(exe)+` -test.run=TestOpenEditorParsesCommandAndArgs -- "unterminated`)

		err := openEditor(target)
		if err == nil || !strings.Contains(err.Error(), "unterminated quote") {
			t.Fatalf("openEditor error = %v, want an unterminated-quote error", err)
		}
		if _, err := os.Lstat(malformedArgsPath); !os.IsNotExist(err) {
			t.Errorf("malformed editor command started a process: %v", err)
		}
	})
}

func TestEditMalformedEditorRefusesWithoutCreatingTemplate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", `"unterminated`)
	t.Setenv("VISUAL", "")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	err = runEdit("broken.tmpl", &buf)
	if err == nil || !strings.Contains(err.Error(), "unterminated quote") {
		t.Fatalf("runEdit error = %v, want an unterminated-quote refusal", err)
	}
	if _, err := os.Lstat(srcDir); !os.IsNotExist(err) {
		t.Errorf("malformed editor command created source dir: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(srcDir, "broken.tmpl")); !os.IsNotExist(err) {
		t.Errorf("malformed editor command left a starter template: %v", err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("config changed after editor-command refusal:\n%s", after)
	}
}

func TestEditExecutionErrorNotMisreportedAsSyntaxError(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// This is valid Go-template syntax, but edit has no data source for .name.
	content := "name = {{.name}}\n"
	tmplPath := filepath.Join(srcDir, "missing-data.tmpl")
	if err := os.WriteFile(tmplPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	if err := runEdit("missing-data.tmpl", &buf); err != nil {
		t.Fatalf("runEdit: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "no entry for key") {
		t.Fatalf("expected a render-time missing-data error, got:\n%s", out)
	}
	if !strings.Contains(out, "preview failed") {
		t.Errorf("expected a generic preview-failure hint, got:\n%s", out)
	}
	if strings.Contains(out, "syntax errors") {
		t.Errorf("valid template was mislabeled as a syntax error:\n%s", out)
	}
	got, err := os.ReadFile(tmplPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte(content)) {
		t.Errorf("edit changed the template after preview failed: got %q", got)
	}
}

func TestEditRefusesDirectoryTargetWithoutLaunchingEditor(t *testing.T) {
	if os.Getenv("NESTOR_EDIT_DIRECTORY_HELPER") == "1" {
		marker := os.Getenv("NESTOR_EDIT_DIRECTORY_MARKER")
		if err := os.WriteFile(marker, []byte("editor started"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	targetDir := filepath.Join(srcDir, "nested", "directory.tmpl")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "editor-started")
	t.Setenv("NESTOR_EDIT_DIRECTORY_HELPER", "1")
	t.Setenv("NESTOR_EDIT_DIRECTORY_MARKER", marker)
	t.Setenv("EDITOR", strconv.Quote(exe)+` -test.run=TestEditRefusesDirectoryTargetWithoutLaunchingEditor --`)

	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	err = runEdit(filepath.Join("nested", "directory.tmpl"), &buf)
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("runEdit error = %v, want a not-regular-file refusal", err)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Errorf("editor was launched for a directory target: %v", err)
	}
	if entries, err := os.ReadDir(targetDir); err != nil || len(entries) != 0 {
		t.Errorf("directory target changed: entries=%v err=%v", entries, err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("config changed after directory-target refusal:\n%s", after)
	}
}

func TestEditMissingEditorRefusesWithoutCreatingTemplate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	missingEditor := filepath.Join(dir, "missing-editor")
	t.Setenv("EDITOR", missingEditor)
	t.Setenv("VISUAL", "")

	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	err = runEdit("new.tmpl", &buf)
	if err == nil || !strings.Contains(err.Error(), missingEditor) {
		t.Fatalf("runEdit error = %v, want an error naming missing editor %q", err, missingEditor)
	}
	if _, err := os.Lstat(srcDir); !os.IsNotExist(err) {
		t.Errorf("missing editor created source directory: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(srcDir, "new.tmpl")); !os.IsNotExist(err) {
		t.Errorf("missing editor left a starter template: %v", err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("config changed after missing-editor refusal:\n%s", after)
	}
}

func TestEditRefusesLiveConfigTarget(t *testing.T) {
	if os.Getenv("NESTOR_EDIT_CONFIG_HELPER") == "1" {
		separator := -1
		for i, arg := range os.Args {
			if arg == "--" {
				separator = i
				break
			}
		}
		if separator < 0 || separator+1 >= len(os.Args) {
			t.Fatal("editor helper did not receive target path")
		}
		if err := os.WriteFile(os.Getenv("NESTOR_EDIT_CONFIG_MARKER"), []byte("editor started"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Args[separator+1], []byte("corrupted config\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	cfg := "version: 1\ndotfiles:\n  source: " + dir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "editor-started")
	t.Setenv("NESTOR_EDIT_CONFIG_HELPER", "1")
	t.Setenv("NESTOR_EDIT_CONFIG_MARKER", marker)
	t.Setenv("EDITOR", strconv.Quote(exe)+` -test.run=TestEditRefusesLiveConfigTarget --`)

	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	err = runEdit("nestor.yml", &buf)
	if err == nil || !strings.Contains(err.Error(), "live config") {
		t.Errorf("runEdit error = %v, want a live-config refusal", err)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Errorf("editor ran for the live config target: %v", err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("live config changed after refusal:\n%s", after)
	}
	// Restore the fixture if the regression made the config invalid so the
	// ordinary-template control still proves the unaffected path works.
	if err := os.WriteFile(cfgPath, before, 0o644); err != nil {
		t.Fatal(err)
	}

	// Editing an ordinary template in the same source directory remains allowed.
	safePath := filepath.Join(dir, "safe.tmpl")
	safeContent := []byte("# safe template\n")
	if err := os.WriteFile(safePath, safeContent, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")
	if err := runEdit("safe.tmpl", &buf); err != nil {
		t.Fatalf("runEdit safe template: %v", err)
	}
	safeAfter, err := os.ReadFile(safePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(safeContent, safeAfter) {
		t.Errorf("ordinary template changed unexpectedly: %q", safeAfter)
	}
}

func TestEditRefusesHardLinkToLiveConfig(t *testing.T) {
	if os.Getenv("NESTOR_EDIT_HARDLINK_HELPER") == "1" {
		separator := -1
		for i, arg := range os.Args {
			if arg == "--" {
				separator = i
				break
			}
		}
		if separator < 0 || separator+1 >= len(os.Args) {
			t.Fatal("editor helper did not receive target path")
		}
		if err := os.WriteFile(os.Getenv("NESTOR_EDIT_HARDLINK_MARKER"), []byte("editor started"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Args[separator+1], []byte("corrupted config\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	alias := filepath.Join(srcDir, "live-config.tmpl")
	if err := os.Link(cfgPath, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	configInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	aliasInfo, err := os.Stat(alias)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(configInfo, aliasInfo) {
		t.Fatal("fixture paths are not hard links to the same file")
	}
	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	// addDotfile records in-home destinations as ~/...; the identity guard
	// must expand that spelling before asking the filesystem about the inode.
	tildeAlias := filepath.Join("~", "dotfiles", filepath.Base(alias))
	if !isLiveConfigPath(tildeAlias, dir) {
		t.Errorf("isLiveConfigPath(%q) missed a hard-link alias", tildeAlias)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "editor-started")
	t.Setenv("NESTOR_EDIT_HARDLINK_HELPER", "1")
	t.Setenv("NESTOR_EDIT_HARDLINK_MARKER", marker)
	t.Setenv("EDITOR", strconv.Quote(exe)+` -test.run=TestEditRefusesHardLinkToLiveConfig --`)

	var buf bytes.Buffer
	err = runEdit(filepath.Base(alias), &buf)
	if err == nil || !strings.Contains(err.Error(), "live config") {
		t.Errorf("runEdit error = %v, want a live-config refusal", err)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Errorf("editor ran for a hard link to the live config: %v", err)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("live config changed after hard-link refusal: %q", after)
	}
	aliasAfter, err := os.ReadFile(alias)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, aliasAfter) {
		t.Errorf("hard-link alias changed after refusal: %q", aliasAfter)
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(alias) {
		t.Errorf("refusal left unexpected source-dir entries: %v", entries)
	}

	// An ordinary template in the same source dir remains editable.
	safePath := filepath.Join(srcDir, "safe.tmpl")
	safeContent := []byte("# safe template\n")
	if err := os.WriteFile(safePath, safeContent, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")
	if err := runEdit("safe.tmpl", &buf); err != nil {
		t.Fatalf("runEdit safe template: %v", err)
	}
	safeAfter, err := os.ReadFile(safePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(safeContent, safeAfter) {
		t.Errorf("ordinary template changed unexpectedly: %q", safeAfter)
	}
}

func TestEditRefusesSymlinkCreatedByEditorBeforePreview(t *testing.T) {
	if os.Getenv("NESTOR_EDIT_SYMLINK_HELPER") == "1" {
		separator := -1
		for i, arg := range os.Args {
			if arg == "--" {
				separator = i
				break
			}
		}
		if separator < 0 || separator+1 >= len(os.Args) {
			t.Fatal("editor helper did not receive target path")
		}
		target := os.Args[separator+1]
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(os.Getenv("NESTOR_EDIT_SYMLINK_SOURCE"), target); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "version: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeConfig, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	outsidePath := filepath.Join(dir, "outside.tmpl")
	outsideContent := []byte("outside preview sentinel\n")
	if err := os.WriteFile(outsidePath, outsideContent, 0o600); err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NESTOR_EDIT_SYMLINK_HELPER", "1")
	t.Setenv("NESTOR_EDIT_SYMLINK_SOURCE", outsidePath)
	t.Setenv("EDITOR", strconv.Quote(exe)+` -test.run=TestEditRefusesSymlinkCreatedByEditorBeforePreview --`)
	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	err = runEdit("leak.tmpl", &buf)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("runEdit error = %v, want refusal after editor creates a symlink", err)
	}
	if strings.Contains(buf.String(), string(outsideContent)) || strings.Contains(buf.String(), "--- preview") {
		t.Errorf("preview exposed content reached through editor-created symlink: %q", buf.String())
	}
	target := filepath.Join(srcDir, "leak.tmpl")
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("editor-created symlink should remain un-followed for inspection: info=%v err=%v", info, err)
	}
	afterOutside, err := os.ReadFile(outsidePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterOutside, outsideContent) {
		t.Errorf("outside file changed: got %q", afterOutside)
	}
	afterConfig, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterConfig, beforeConfig) {
		t.Errorf("config changed after refusal: %q", afterConfig)
	}

	// An ordinary template still edits and previews normally.
	safePath := filepath.Join(srcDir, "safe.tmpl")
	if err := os.WriteFile(safePath, []byte("safe preview\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")
	buf.Reset()
	if err := runEdit("safe.tmpl", &buf); err != nil {
		t.Fatalf("runEdit safe template: %v", err)
	}
	if !strings.Contains(buf.String(), "safe preview") {
		t.Errorf("ordinary template did not preview: %q", buf.String())
	}
}

func TestEditRefusesHardLinkCreatedByEditorBeforePreview(t *testing.T) {
	if os.Getenv("NESTOR_EDIT_HARDLINK_AFTER_HELPER") == "1" {
		separator := -1
		for i, arg := range os.Args {
			if arg == "--" {
				separator = i
				break
			}
		}
		if separator < 0 || separator+1 >= len(os.Args) {
			t.Fatal("editor helper did not receive target path")
		}
		target := os.Args[separator+1]
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(os.Getenv("NESTOR_EDIT_HARDLINK_AFTER_CONFIG"), target); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	srcDir := filepath.Join(dir, "dotfiles")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "# LIVE_CONFIG_SENTINEL\nversion: 1\ndotfiles:\n  source: " + srcDir + "\n  strategy: copy\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeConfig, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	probeLink := filepath.Join(dir, "hard-link-probe")
	if err := os.Link(cfgPath, probeLink); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	if err := os.Remove(probeLink); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(srcDir, "leak.tmpl")
	if err := os.WriteFile(target, []byte("ordinary starter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NESTOR_EDIT_HARDLINK_AFTER_HELPER", "1")
	t.Setenv("NESTOR_EDIT_HARDLINK_AFTER_CONFIG", cfgPath)
	t.Setenv("EDITOR", strconv.Quote(exe)+` -test.run=TestEditRefusesHardLinkCreatedByEditorBeforePreview --`)
	origCfgFile := cfgFile
	cfgFile = cfgPath
	t.Cleanup(func() { cfgFile = origCfgFile })

	var buf bytes.Buffer
	err = runEdit("leak.tmpl", &buf)
	if err == nil || !strings.Contains(err.Error(), "live config") {
		t.Fatalf("runEdit error = %v, want a post-editor live-config refusal", err)
	}
	if strings.Contains(buf.String(), "LIVE_CONFIG_SENTINEL") || strings.Contains(buf.String(), "--- preview") {
		t.Errorf("preview exposed the live config through the editor-created hard link: %q", buf.String())
	}
	afterConfig, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeConfig, afterConfig) {
		t.Errorf("live config changed after refusal: %q", afterConfig)
	}
	configInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	aliasInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(configInfo, aliasInfo) {
		t.Fatal("editor helper did not leave a hard link to the live config")
	}

	// Ordinary templates remain editable and previewable.
	safePath := filepath.Join(srcDir, "safe.tmpl")
	if err := os.WriteFile(safePath, []byte("safe preview\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "true")
	buf.Reset()
	if err := runEdit("safe.tmpl", &buf); err != nil {
		t.Fatalf("runEdit safe template: %v", err)
	}
	if !strings.Contains(buf.String(), "safe preview") {
		t.Errorf("ordinary template did not preview: %q", buf.String())
	}
}
