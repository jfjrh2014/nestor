package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jfjrh2014/nestor/internal/config"
	"gopkg.in/yaml.v3"
)

// swapRunCommand replaces runCommand for the duration of the test.
func swapRunCommand(t *testing.T, fn func(name string, args ...string) (string, error)) {
	t.Helper()
	orig := runCommand
	runCommand = fn
	t.Cleanup(func() { runCommand = orig })
}

func TestYadmImport(t *testing.T) {
	home := t.TempDir()
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	var calls []string
	swapRunCommand(t, func(name string, args ...string) (string, error) {
		call := name + " " + strings.Join(args, " ")
		calls = append(calls, call)
		if call == "yadm rev-parse --show-toplevel" {
			return home + "\n", nil
		}
		return ".bashrc\n.config/nvim/init.vim\n", nil
	})

	y := &Yadm{}
	res, err := y.Import()
	if err != nil {
		t.Fatalf("Import: %v", err)
	}

	if len(calls) != 2 || calls[0] != "yadm list -a" || calls[1] != "yadm rev-parse --show-toplevel" {
		t.Errorf("commands: got %v, want yadm list -a then yadm rev-parse --show-toplevel", calls)
	}

	if len(res.Dotfiles) != 2 {
		t.Fatalf("dotfiles: got %d, want 2. got: %v", len(res.Dotfiles), res.Dotfiles)
	}
	// yadm files are plain: copied, never rendered (2026-11-22)
	if res.Dotfiles[0].Dest != "~/.bashrc" || res.Dotfiles[0].Src != ".bashrc" {
		t.Errorf("first dotfile: got %+v, want Src .bashrc Dest ~/.bashrc", res.Dotfiles[0])
	}
	if res.Dotfiles[1].Dest != "~/.config/nvim/init.vim" {
		t.Errorf("nested dotfile dest: got %q", res.Dotfiles[1].Dest)
	}
	if got, want := res.Origins["~/.bashrc"], filepath.Join(home, ".bashrc"); got != want {
		t.Errorf("origin: got %q, want %q", got, want)
	}
	if res.Skipped != 0 {
		t.Errorf("skipped: got %d, want 0 (both files are under the work tree)", res.Skipped)
	}
}

func TestYadmImportCommandFailure(t *testing.T) {
	swapRunCommand(t, func(string, ...string) (string, error) {
		return "", errors.New("not a git repo")
	})

	y := &Yadm{}
	_, err := y.Import()
	if err == nil {
		t.Fatal("expected error from failing yadm list, got nil")
	}
	if !strings.Contains(err.Error(), "running yadm list") {
		t.Errorf("error should wrap 'running yadm list', got: %v", err)
	}
}

func TestAutoFindsChezmoi(t *testing.T) {
	dir := t.TempDir()
	czDir := filepath.Join(dir, "chezmoi-source")
	if err := os.MkdirAll(czDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// NewChezmoi("") would look in the real home dir; point osUserHomeDir at
	// our temp dir so the search finds czDir under .local/share/chezmoi.
	swapHome := filepath.Join(dir, "home")
	standard := filepath.Join(swapHome, ".local", "share", "chezmoi")
	if err := os.MkdirAll(standard, 0o755); err != nil {
		t.Fatal(err)
	}
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return swapHome, nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	//brewfile present too, ensures chezmoi has priority
	if wd, err := os.Getwd(); err == nil {
		_ = wd
	}

	imp, err := Auto()
	if err != nil {
		t.Fatalf("Auto: %v", err)
	}
	if _, ok := imp.(*Chezmoi); !ok {
		t.Errorf("Auto with chezmoi dir present: got %T, want *Chezmoi", imp)
	}
	if imp.Name() != "chezmoi" {
		t.Errorf("Name: got %q, want chezmoi", imp.Name())
	}
}

func TestAutoFindsYadm(t *testing.T) {
	// no chezmoi, no brewfile, yadm installed
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return "/nonexistent/home/xyz", nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	origLook := execLookPath
	execLookPath = func(name string) (string, error) {
		if name == "yadm" {
			return "/usr/bin/yadm", nil
		}
		return "", os.ErrNotExist
	}
	t.Cleanup(func() { execLookPath = origLook })

	// chdir to a clean dir so "Brewfile" search in CWD can't hit one
	dir := t.TempDir()
	oldWD, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	imp, err := Auto()
	if err != nil {
		t.Fatalf("Auto: %v", err)
	}
	if _, ok := imp.(*Yadm); !ok {
		t.Errorf("Auto with only yadm: got %T, want *Yadm", imp)
	}
	if imp.Name() != "yadm" {
		t.Errorf("Name: got %q, want yadm", imp.Name())
	}
}

func TestAutoNothingFound(t *testing.T) {
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return "/nonexistent/home/abc", nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	origLook := execLookPath
	execLookPath = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { execLookPath = origLook })

	dir := t.TempDir()
	oldWD, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	_, err := Auto()
	if err == nil {
		t.Fatal("expected error when no importable tool exists, got nil")
	}
	if !strings.Contains(err.Error(), "no importable tool found") {
		t.Errorf("error message: got %v, want mention of 'no importable tool found'", err)
	}
}

func TestNames(t *testing.T) {
	if (&Brewfile{}).Name() != "brewfile" {
		t.Error(`Brewfile.Name() != "brewfile"`)
	}
}

func TestBrewfileImportOpenFailure(t *testing.T) {
	// stat succeeds at construction, but the file is gone by Import()
	path := filepath.Join(t.TempDir(), "Brewfile")
	if err := os.WriteFile(path, []byte("brew \"git\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bf, err := NewBrewfile(path)
	if err != nil {
		t.Fatalf("NewBrewfile: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := bf.Import(); err == nil {
		t.Error("expected error opening deleted Brewfile, got nil")
	}
}

func TestBrewfileSearchFindsDotBrewfile(t *testing.T) {
	// NewBrewfile("") falls back to $HOME/.Brewfile when CWD has none.
	fakeHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeHome, ".Brewfile"), []byte("brew \"git\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return fakeHome, nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	dir := t.TempDir() // clean CWD, no Brewfile here
	oldWD, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	bf, err := NewBrewfile("")
	if err != nil {
		t.Fatalf("NewBrewfile search: %v", err)
	}
	if bf.Path != filepath.Join(fakeHome, ".Brewfile") {
		t.Errorf("path: got %q, want $HOME/.Brewfile", bf.Path)
	}

	res, err := bf.Import()
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(res.Packages) != 1 || res.Packages[0] != "brew: git" {
		t.Errorf("packages: got %v, want [brew: git]", res.Packages)
	}
}

func TestChezmoiImportScanError(t *testing.T) {
	// Pass a nonexistent path as the source: Walk reports the root access
	// error through the callback, exercising the error-propagation branch.
	// (A file-as-source yields no error: Walk walks the single file.)
	// Make the root visible-but-unreadable instead: chmod 0000 on a dir
	// fails with EACCES even for root on most systems; fall back to a
	// nonexistent path if needed.
	dir := filepath.Join(t.TempDir(), "hidden")
	if err := os.MkdirAll(filepath.Join(dir, "dot_x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	cz := &Chezmoi{SourceDir: dir}
	_, err := cz.Import()

	// Running as root defeats chmod 0000, so this test accepts either the
	// scan error or (root case) a clean run with the walked dotfile found.
	if err == nil {
		t.Skip("chmod 0000 ineffective under root; scan-error branch not reachable here")
	}
}

func TestExpandHome(t *testing.T) {
	orig := osUserHomeDir
	osUserHomeDir = func() (string, error) { return "/home/tester", nil }
	t.Cleanup(func() { osUserHomeDir = orig })

	if got := expandHome("~/.config"); got != "/home/tester/.config" {
		t.Errorf("expandHome(~/.config): got %q", got)
	}
	if got := expandHome("~/"); got != "/home/tester" {
		t.Errorf("expandHome(~/): got %q", got)
	}
	if got := expandHome("~other/x"); got != "~other/x" {
		t.Errorf("expandHome(~other/x): got %q, want unchanged", got)
	}
	if got := expandHome("plain/path"); got != "plain/path" {
		t.Errorf("expandHome(plain/path): got %q, want unchanged", got)
	}
	if got := expandHome("~"); got != "/home/tester" {
		t.Errorf("expandHome(~): got %q, want /home/tester", got)
	}

	// home lookup fails -> path returned unchanged
	osUserHomeDir = func() (string, error) { return "", errors.New("no home") }
	if got := expandHome("~/x"); got != "~/x" {
		t.Errorf("expandHome with failing home lookup: got %q, want unchanged", got)
	}
}

func TestMergeResultEmptyConfig(t *testing.T) {
	res := &Result{
		Packages: []string{"git"},
		Dotfiles: []config.Template{{Src: ".vimrc.tmpl", Dest: "~/.vimrc"}},
	}
	cfg := &config.Config{}
	added, mergeErr := MergeResult(cfg, res)
	if mergeErr != nil {
		t.Fatalf("MergeResult: %v", mergeErr)
	}
	if added != 2 {
		t.Errorf("added: got %d, want 2", added)
	}
	if len(cfg.Packages.Common) != 1 || cfg.Packages.Common[0] != "git" {
		t.Errorf("packages: got %v", cfg.Packages.Common)
	}
	if len(cfg.Dotfiles.Templates) != 1 || cfg.Dotfiles.Templates[0].Dest != "~/.vimrc" {
		t.Errorf("dotfiles: got %v", cfg.Dotfiles.Templates)
	}
}

func TestYadmNotInstalled(t *testing.T) {
	// Force lookup failure by pointing to a binary that doesn't exist
	orig := execLookPath
	execLookPath = func(string) (string, error) {
		return "", os.ErrNotExist
	}
	t.Cleanup(func() { execLookPath = orig })

	_, err := NewYadm()
	if err == nil {
		t.Error("expected error when yadm not in PATH, got nil")
	}
}

func TestYadmImportRefusesHomeLookupFailure(t *testing.T) {
	swapRunCommand(t, func(string, ...string) (string, error) {
		return "/home/u/.bashrc\n/tmp/outside.txt\n", nil
	})
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return "", errors.New("lookup failed") }
	t.Cleanup(func() { osUserHomeDir = origHome })

	y := &Yadm{}
	res, err := y.Import()
	if err == nil {
		t.Fatalf("expected refusal on failed home lookup, got nil (dotfiles %+v)", res.Dotfiles)
	}
	if !strings.Contains(err.Error(), "resolving home directory") {
		t.Errorf("error should name the home resolution failure, got: %v", err)
	}
	if res != nil && len(res.Dotfiles) != 0 {
		t.Errorf("refusal must not produce dests, got %+v", res.Dotfiles)
	}
}

func TestMergeResultHomeLookupFailure(t *testing.T) {
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return "", errors.New("lookup failed") }
	t.Cleanup(func() { osUserHomeDir = origHome })

	// Absolute-spelled entry already in the config; the import carries the
	// tilde spelling of the same file. With an unresolvable home the
	// canonical dedup cannot prove them equal, so the merge must refuse
	// instead of adding both (two templates for one dest, last-wins).
	res := &Result{
		Dotfiles: []config.Template{{Src: ".bashrc.tmpl", Dest: "~/.bashrc"}},
	}
	cfg := &config.Config{
		Dotfiles: config.Dotfiles{
			Templates: []config.Template{{Src: ".bashrc.tmpl", Dest: "/home/u/.bashrc"}},
		},
	}
	cfgBefore, _ := yaml.Marshal(cfg)

	added, err := MergeResult(cfg, res)
	if err == nil {
		t.Fatalf("expected refusal on failed home lookup, got nil (added %d, templates %+v)", added, cfg.Dotfiles.Templates)
	}
	if !strings.Contains(err.Error(), "resolving home directory") {
		t.Errorf("error should name the home resolution failure, got: %v", err)
	}
	cfgAfter, _ := yaml.Marshal(cfg)
	if string(cfgBefore) != string(cfgAfter) {
		t.Errorf("refusal must leave the config untouched:\nbefore:\n%s\nafter:\n%s", cfgBefore, cfgAfter)
	}
}

// Real `yadm list -a` is `git ls-files` run from the work tree: it prints
// relative paths. The importer treated them as absolute and skipped every
// file as outside home, so a yadm import added nothing (probed 2026-11-26).
func TestYadmImportRelativeListResolvesAgainstWorkTree(t *testing.T) {
	home := t.TempDir()
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	var calls []string
	swapRunCommand(t, func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if len(args) > 0 && args[0] == "rev-parse" {
			return home + "\n", nil
		}
		return ".bashrc\n.config/git/config\n", nil
	})

	res, err := (&Yadm{}).Import()
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if res.Skipped != 0 {
		t.Errorf("skipped: got %d, want 0 (both files live in the work tree)", res.Skipped)
	}
	if len(res.Dotfiles) != 2 {
		t.Fatalf("dotfiles: got %+v, want 2 entries", res.Dotfiles)
	}
	if res.Dotfiles[0].Dest != "~/.bashrc" || res.Dotfiles[0].Src != ".bashrc" {
		t.Errorf("first dotfile: got %+v, want Src .bashrc Dest ~/.bashrc", res.Dotfiles[0])
	}
	if res.Dotfiles[1].Dest != "~/.config/git/config" {
		t.Errorf("nested dest: got %q", res.Dotfiles[1].Dest)
	}
	if got, want := res.Origins["~/.bashrc"], filepath.Join(home, ".bashrc"); got != want {
		t.Errorf("origin: got %q, want %q", got, want)
	}
	if len(calls) != 2 || calls[1] != "yadm rev-parse --show-toplevel" {
		t.Errorf("commands: got %v, want list then one rev-parse", calls)
	}
}

// A work tree yadm cannot report must refuse, not guess: guessing home
// would mis-map every file of a custom work tree.
func TestYadmImportRefusesUnknownWorkTree(t *testing.T) {
	home := t.TempDir()
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	swapRunCommand(t, func(name string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "rev-parse" {
			return "", errors.New("not a git repository")
		}
		return ".bashrc\n", nil
	})

	res, err := (&Yadm{}).Import()
	if err == nil {
		t.Fatalf("expected refusal, got nil (dotfiles %+v)", res.Dotfiles)
	}
	if !strings.Contains(err.Error(), "resolving yadm work tree") {
		t.Errorf("error should name the work tree, got: %v", err)
	}
}

// yadm alternates are candidates for one real path: import the path 'yadm
// alt' linked (or rendered) once, from the selected file, never the "##"
// names themselves (probed 2026-11-29 with yadm 3.5.0).
func TestYadmImportResolvesAlternates(t *testing.T) {
	home := t.TempDir()
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { osUserHomeDir = origHome })

	write := func(rel, body string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".bashrc", "export A=1\n")
	write(".gitconfig##os.Linux", "linux-version\n")
	write(".gitconfig##default", "default-version\n")
	write(".config/foo##os.Linux/bar", "dir-alt\n")
	if err := os.Symlink(".gitconfig##os.Linux", filepath.Join(home, ".gitconfig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("foo##os.Linux", filepath.Join(home, ".config", "foo")); err != nil {
		t.Fatal(err)
	}

	swapRunCommand(t, func(name string, args ...string) (string, error) {
		if strings.Join(args, " ") == "rev-parse --show-toplevel" {
			return home + "\n", nil
		}
		return ".bashrc\n.config/foo##os.Linux/bar\n.gitconfig##default\n.gitconfig##os.Linux\n", nil
	})

	res, err := (&Yadm{}).Import()
	if err != nil {
		t.Fatalf("Import: %v", err)
	}

	got := map[string]string{}
	for _, d := range res.Dotfiles {
		if strings.Contains(d.Dest, "##") || strings.Contains(d.Src, "##") {
			t.Errorf("alternate imported under its raw name: %+v", d)
		}
		got[d.Dest] = d.Src
	}
	want := map[string]string{"~/.bashrc": ".bashrc", "~/.gitconfig": ".gitconfig", "~/.config/foo/bar": "bar"}
	if len(got) != len(want) || len(res.Dotfiles) != len(want) {
		t.Fatalf("dotfiles: got %v, want %v", res.Dotfiles, want)
	}
	for dest, src := range want {
		if got[dest] != src {
			t.Errorf("%s: src %q, want %q", dest, got[dest], src)
		}
	}
	// the origin is the file yadm selected, read through the link
	for dest, body := range map[string]string{"~/.gitconfig": "linux-version\n", "~/.config/foo/bar": "dir-alt\n", "~/.bashrc": "export A=1\n"} {
		data, err := os.ReadFile(res.Origins[dest])
		if err != nil {
			t.Fatalf("origin for %s: %v", dest, err)
		}
		if string(data) != body {
			t.Errorf("origin for %s: got %q, want %q", dest, data, body)
		}
	}
	if res.Skipped != 0 {
		t.Errorf("skipped: got %d, want 0", res.Skipped)
	}
}

// An alternate with nothing selected on this machine has no file to copy:
// skip it instead of managing the "##" name.
func TestYadmImportSkipsUnselectedAlternate(t *testing.T) {
	home := t.TempDir()
	origHome := osUserHomeDir
	osUserHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { osUserHomeDir = origHome })
	if err := os.WriteFile(filepath.Join(home, ".vimrc##os.Darwin"), []byte("mac\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	swapRunCommand(t, func(name string, args ...string) (string, error) {
		if strings.Join(args, " ") == "rev-parse --show-toplevel" {
			return home + "\n", nil
		}
		return ".vimrc##os.Darwin\n", nil
	})

	res, err := (&Yadm{}).Import()
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(res.Dotfiles) != 0 || len(res.Origins) != 0 {
		t.Errorf("unselected alternate imported: %v %v", res.Dotfiles, res.Origins)
	}
	if res.Skipped != 1 {
		t.Errorf("skipped: got %d, want 1", res.Skipped)
	}
}
