package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jfjrh2014/nestor/internal/config"
	"github.com/jfjrh2014/nestor/internal/dotfiles"
	"github.com/jfjrh2014/nestor/internal/fsutil"
	"github.com/jfjrh2014/nestor/internal/importer"
	"github.com/jfjrh2014/nestor/internal/pathutil"
	"github.com/spf13/cobra"
)

var addCmd = &cobra.Command{
	Use:   "add [package|dotfile|secret] <name>",
	Short: "Add a package, dotfile, or secret to nestor.yml",
	Long: `Interactively add items to your nestor.yml config.

Examples:
  nestor add package ripgrep
  nestor add dotfile ~/.bashrc
  nestor add secret github_token`,
	Args: cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runAdd(args[0], args[1])
	},
}

func init() {
	addCmd.Flags().StringVarP(&addProfileFlag, "profile", "p", "", "add to a named profile instead of the common/base sections")
	rootCmd.AddCommand(addCmd)
}

// addProfileFlag names the profile that 'nestor add --profile' targets.
var addProfileFlag string

func runAdd(kind, name string) error {
	return runAddIO(kind, name, addProfileFlag, os.Stdin, os.Stdout)
}

func runAddIO(kind, name, profileName string, in io.Reader, out io.Writer) error {
	switch kind {
	case "package", "pkg":
		return addPackage(name, profileName, out)
	case "dotfile", "dot":
		return addDotfile(name, profileName, out)
	case "secret":
		return addSecret(name, profileName, in, out)
	default:
		return fmt.Errorf("unknown type %q — use package, dotfile, or secret", kind)
	}
}

// resolveAddTarget loads the config for an add operation and returns it with
// the validated target profile name ("" = base sections). An unknown profile
// is a hard error before anything is written: profile targeting steers items
// into profiles.<name>, which only exists if the user declared it.
func resolveAddTarget(profileName string) (*config.Config, string, error) {
	path := configPath()
	cfg, err := config.Load(path)
	if err != nil {
		return nil, "", fmt.Errorf("add: %w", err)
	}
	if profileName != "" && !cfg.ValidProfile(profileName) {
		return nil, "", fmt.Errorf("add: unknown profile %q — define profiles.%s in %s first", profileName, profileName, path)
	}
	return cfg, profileName, nil
}

func addPackage(name, profileName string, out io.Writer) error {
	if name == "" {
		return fmt.Errorf("add package: name is required")
	}
	path := configPath()
	cfg, profileName, err := resolveAddTarget(profileName)
	if err != nil {
		return fmt.Errorf("add package: %w", err)
	}

	if profileName != "" {
		prof := cfg.Profiles[profileName]
		for _, p := range prof.Packages {
			if p == name {
				fmt.Fprintf(out, "nestor: %s already in profile %s packages\n", name, profileName)
				return nil
			}
		}
		for _, p := range cfg.Packages.Common {
			if p == name {
				fmt.Fprintf(out, "nestor: warning: %q is already in common packages — profile entry is redundant (base installs run under every profile)\n", name)
				break
			}
		}
		prof.Packages = append(prof.Packages, name)
		cfg.Profiles[profileName] = prof
		if err := writeConfig(path, cfg); err != nil {
			return err
		}
		fmt.Fprintf(out, "nestor: added package %q to profile %s\n", name, profileName)
		return nil
	}

	// Check if already declared
	for _, p := range cfg.Packages.Common {
		if p == name {
			fmt.Fprintf(out, "nestor: %s already in common packages\n", name)
			return nil
		}
	}

	cfg.Packages.Common = append(cfg.Packages.Common, name)
	if err := writeConfig(path, cfg); err != nil {
		return err
	}

	fmt.Fprintf(out, "nestor: added package %q to common list\n", name)
	return nil
}

func addDotfile(name, profileName string, out io.Writer) error {
	if name == "" {
		return fmt.Errorf("add dotfile: name is required")
	}
	path := configPath()
	cfg, profileName, err := resolveAddTarget(profileName)
	if err != nil {
		return fmt.Errorf("add dotfile: %w", err)
	}

	// Resolve the path. The file must exist, so the resolution has to agree
	// with what Stat can actually see. Tilde forms resolve through
	// pathutil.ResolveHome — the same rule the injector and every write
	// boundary apply: the ~user/... form is refused up front instead of
	// passing through to the not-found check, and an unavailable home
	// lookup refuses any tilde dest instead of silently re-rooting it. The
	// old filepath.Join(home, name[1:]) glued "~/.bashrc" to the filesystem
	// root when the lookup failed (Join("", "/.bashrc") is "/.bashrc") and
	// captured /.bashrc's content when that file happened to exist (probed
	// 2026-11-03).
	absPath := name
	home := addDotfileHome()
	if strings.HasPrefix(name, "~") {
		resolved, resolveErr := pathutil.ResolveHome(name, home)
		if resolveErr != nil {
			return fmt.Errorf("add dotfile: %w", resolveErr)
		}
		absPath = resolved
	} else if !filepath.IsAbs(name) {
		absPath, err = addDotfileAbs(name)
		if err != nil {
			return fmt.Errorf("add dotfile: resolve source path %q: %w", name, err)
		}
	}

	// The source file must exist: add records src: <base>.tmpl in the config,
	// and a template whose source is missing reports src-missing on every
	// future 'nestor up' — a typo should be refused here, not fossilized in
	// nestor.yml.
	if _, err := os.Stat(absPath); err != nil {
		return fmt.Errorf("add dotfile: source %s not found: %v", absPath, err)
	}

	// Record the dest in a form every machine and every working directory
	// agrees on. The raw argument was written as-is: a relative ".vimrc"
	// became dest ".vimrc", which 'up' then deployed into whatever directory
	// it ran from, and an absolute path under HOME pinned the entry to this
	// machine's home (both probed 2026-11-25 with the HEAD binary).
	name = portableDest(name, absPath, home)

	// Session #113: a dest that is a declared secret inject target would have
	// every deploy silently overwrite the injected value, and a dest of
	// nestor's own config would rewrite the config that drives it. Refuse
	// here (before the template is materialized) instead of fossilizing a
	// mapping in nestor.yml that bricks the next load.
	//
	// The home used for these identity comparisons must be the SAME home the
	// dest was resolved against (addDotfileHome above): a fresh raw lookup
	// here discarded the seam's value, so with HOME unavailable the guards
	// compared a tilde-declared inject target against a cwd-canonicalized
	// absolute dest and an absolute-spelled add of the same file sailed
	// through (probed 2026-11-04: exit 0, mapping fossilized, every later
	// deploy overwrites the injected value).
	if isLiveConfigPath(name, home) {
		return fmt.Errorf("add dotfile: dest %s is nestor's own config file — every deploy would rewrite the config that drives it", name)
	}
	collides, collideErr := collidesWithInjectTarget(name, cfg.InjectTargetDests(), home)
	if collideErr != nil {
		return fmt.Errorf("add dotfile: %w", collideErr)
	}
	if collides {
		return fmt.Errorf("add dotfile: dest %s is a declared secret inject target — deploying the template overwrites the injected value", name)
	}

	// Figure out filename for src. The captured file is the user's real
	// dotfile, not a template: recording it as <base>.tmpl made 'up' render
	// it, so a .bashrc alias with docker's --format '{{.Names}}' failed with
	// "nil data; no entry for key" and never deployed again (probed
	// 2026-11-23). Keep the .tmpl name only when the content renders back to
	// itself; otherwise record a plain copy under the file's own name (a
	// name already ending in .tmpl gets .literal, the importer's rule). A
	// re-add of a dest already recorded on <base>.tmpl keeps that name.
	base := filepath.Base(absPath)
	srcName := base + ".tmpl"
	content, readErr := os.ReadFile(absPath)
	if readErr != nil {
		return fmt.Errorf("add dotfile: read %s: %w", absPath, readErr)
	}
	sourceDir := cfg.Dotfiles.Source
	if sourceDir == "" {
		sourceDir = config.DefaultDotfilesSource()
	}
	if !dotfiles.RendersToItself(content) && !ownsSrc(templateSrcOwners(cfg, sourceDir, filepath.Join(sourceDir, srcName)), name, home) {
		srcName = importer.PlainSrc(base)
	}

	// Materialize the template into the source dir, mirroring 'nestor sync'
	// capture: without it the recorded src points at a file that never
	// exists and every 'nestor up' reports src-missing. An existing template
	// is the user's working copy — never re-copied over.
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		return fmt.Errorf("add dotfile: create source dir: %w", err)
	}
	tmplPath := filepath.Join(sourceDir, srcName)

	// The <base>.tmpl name is only unique per basename: ~/.config/git/config
	// and ~/.ssh/config both want config.tmpl. When the name already backs a
	// template for a DIFFERENT file, the keep-existing branch below would
	// record the second dest against the first file's template, and the
	// next 'nestor up' deploys git's config over ~/.ssh/config (probed
	// 2026-11-12: both adds exit 0, ssh config destroyed). Pick the first
	// <base>-N.tmpl that is this dest's own (a re-add) or wholly unused.
	if owners := templateSrcOwners(cfg, sourceDir, tmplPath); hasOtherOwner(owners, name, home) {
		for n := 2; ; n++ {
			cand := importer.NumberedSrc(srcName, n)
			candPath := filepath.Join(sourceDir, cand)
			candOwners := templateSrcOwners(cfg, sourceDir, candPath)
			if hasOtherOwner(candOwners, name, home) {
				continue
			}
			if len(candOwners) == 0 {
				// Unclaimed but present on disk: an orphan of unknown
				// content, not this file's working copy. Skip it.
				if _, statErr := os.Lstat(candPath); statErr == nil {
					continue
				}
			}
			fmt.Fprintf(out, "nestor: %s already backs another dotfile — using %s\n", srcName, cand)
			srcName, tmplPath = cand, candPath
			break
		}
	}

	if _, err := os.Stat(tmplPath); err == nil {
		fmt.Fprintf(out, "nestor: kept existing template %s (not re-copied)\n", tmplPath)
	} else if err := fsutil.CopyFileSync(absPath, tmplPath); err != nil {
		return fmt.Errorf("add dotfile: copy template: %w", err)
	}

	// Check for duplicate destination — validate() rejects dup dests, so
	// writing one here would brick every subsequent config load.
	if profileName != "" {
		prof := cfg.Profiles[profileName]
		for _, t := range prof.Dotfiles {
			// Same expanded-shape rule as the base dup check above.
			if t.Dest == name || pathutil.SamePath(t.Dest, name, home) {
				fmt.Fprintf(out, "nestor: dotfile %s already in profile %s (src: %s) — same file as %s\n", name, profileName, t.Src, t.Dest)
				return nil
			}
		}
		for _, t := range cfg.Dotfiles.Templates {
			if t.Dest == name || pathutil.SamePath(t.Dest, name, home) {
				fmt.Fprintf(out, "nestor: warning: dotfile %s overrides the base template (%s) — profile deploys last and wins\n", name, t.Src)
				break
			}
		}
		prof.Dotfiles = append(prof.Dotfiles, config.Template{
			Src:  srcName,
			Dest: name, // keep original (with ~ if provided)
		})
		cfg.Profiles[profileName] = prof
		if err := writeConfig(path, cfg); err != nil {
			return err
		}
		fmt.Fprintf(out, "nestor: added dotfile %s to profile %s → src: %s\n", name, profileName, srcName)
		return nil
	}
	for _, t := range cfg.Dotfiles.Templates {
		// Same file, different spelling ("~/.bashrc" vs the absolute form):
		// the raw compare let both entries coexist and two templates deployed
		// to one dest last-wins.
		if t.Dest == name || pathutil.SamePath(t.Dest, name, home) {
			fmt.Fprintf(out, "nestor: dotfile %s already in config (src: %s) — same file as %s\n", name, t.Src, t.Dest)
			return nil
		}
	}

	template := config.Template{
		Src:  srcName,
		Dest: name, // keep original (with ~ if provided)
	}

	cfg.Dotfiles.Templates = append(cfg.Dotfiles.Templates, template)
	if err := writeConfig(path, cfg); err != nil {
		return err
	}

	fmt.Fprintf(out, "nestor: added dotfile %s → src: %s\n", name, srcName)
	return nil
}

func addSecret(name, profileName string, in io.Reader, out io.Writer) error {
	if name == "" {
		return fmt.Errorf("add secret: name is required")
	}
	path := configPath()
	cfg, profileName, err := resolveAddTarget(profileName)
	if err != nil {
		return fmt.Errorf("add secret: %w", err)
	}

	// Default to env provider if unset
	if cfg.Secrets.Provider == "" {
		cfg.Secrets.Provider = "env"
	}

	// Check for duplicate key — a second entry with the same key is almost
	// always a mistake and would cause ResolveAll to overwrite silently.
	if profileName != "" {
		prof := cfg.Profiles[profileName]
		for _, m := range prof.SecretMappings {
			if m.Key == name {
				fmt.Fprintf(out, "nestor: secret %q already in profile %s\n", name, profileName)
				return nil
			}
		}
		for _, m := range cfg.Secrets.Mappings {
			if m.Key == name {
				fmt.Fprintf(out, "nestor: warning: secret %q is already declared in the base config — the profile value resolves over it, and base inject targets receive the profile value\n", name)
				break
			}
		}
		dest, pattern, promptErr := promptInjectTarget(name, cfg.TemplateDests(), in, out)
		if promptErr != nil {
			return fmt.Errorf("add secret: %w", promptErr)
		}
		if dest == "" || pattern == "" {
			return errNoInjectTarget(name, out)
		}
		inject := map[string]string{dest: pattern}
		prof.SecretMappings = append(prof.SecretMappings, config.Mapping{Key: name, Inject: inject})
		cfg.Profiles[profileName] = prof
		if err := writeConfig(path, cfg); err != nil {
			return err
		}
		fmt.Fprintf(out, "nestor: added secret %q to profile %s\n", name, profileName)
		return nil
	}
	for _, m := range cfg.Secrets.Mappings {
		if m.Key == name {
			fmt.Fprintf(out, "nestor: secret %q already in config\n", name)
			return nil
		}
	}

	// Prompt for an injection target so the written config passes validate().
	// An empty inject map bricks every other nestor command because Load()
	// runs validate() on every invocation.
	dest, pattern, promptErr := promptInjectTarget(name, cfg.TemplateDests(), in, out)
	if promptErr != nil {
		return fmt.Errorf("add secret: %w", promptErr)
	}
	if dest == "" || pattern == "" {
		return errNoInjectTarget(name, out)
	}

	inject := map[string]string{dest: pattern}

	mapping := config.Mapping{
		Key:    name,
		Inject: inject,
	}

	cfg.Secrets.Mappings = append(cfg.Secrets.Mappings, mapping)
	if err := writeConfig(path, cfg); err != nil {
		return err
	}

	fmt.Fprintf(out, "nestor: added secret %q (provider: %s)\n", name, cfg.Secrets.Provider)
	return nil
}

// errNoInjectTarget refuses a secret add whose inject prompt was skipped
// (blank line or closed stdin). validate() rejects a mapping with an empty
// inject map, and Load() runs validate() on every command, so writing one
// bricked every later nestor invocation — including the 'list' and 'edit'
// a user would reach for to fix it. Nothing is written.
func errNoInjectTarget(name string, out io.Writer) error {
	fmt.Fprintf(out, "nestor: refusing secret %s: an inject target is required (nestor.yml rejects a secret with nowhere to inject)\n", name)
	return fmt.Errorf("add secret: %q needs an inject target — re-run and give a file path", name)
}

// promptInjectHome resolves the current user's home directory for inject
// target validation, returning "" when the lookup fails — the same contract
// restore.userHome uses. Tests override it to pin the HOME-unavailable path.
var promptInjectHome = func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// addDotfileHome is promptInjectHome's counterpart for the add-dotfile path
// resolution: "" when the lookup fails, overridable in tests. ResolveHome
// refuses every tilde form against an empty home, which is the fix's
// contract — never re-root a tilde dest at a guessed location.
var addDotfileHome = promptInjectHome

// addDotfileAbs resolves a relative source against the process working
// directory. Tests replace it to exercise resolution failures deterministically.
var addDotfileAbs = filepath.Abs

// portableDest returns the dest to record for a dotfile the user named as
// name, which resolved to absPath. A tilde spelling is kept as typed. Any
// other path under home is recorded as ~/<rel> so the config works on a
// machine with a different home; a path outside home is recorded as its
// clean absolute form so it never depends on the cwd 'up' runs from.
func portableDest(name, absPath, home string) string {
	if strings.HasPrefix(name, "~") {
		return name
	}
	abs := filepath.Clean(absPath)
	if home == "" || !filepath.IsAbs(home) {
		return abs
	}
	rel, err := filepath.Rel(filepath.Clean(home), abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return abs
	}
	return "~/" + filepath.ToSlash(rel)
}

// promptInjectTarget asks the user for a dest path and template pattern for
// the new secret. Both are optional — an empty line skips the target. The
// pattern defaults to "key: {{.<name>}}" (matching the PLAN.md example form)
// when only a dest is given. The dest is validated with the same rule the
// injector applies at deploy time (pathutil.ResolveHome): a tilde form the
// injector will refuse forever — "~root/...", or any "~" path when the home
// lookup fails — is refused here with an error, so the add aborts instead of
// fossilizing a target in nestor.yml that bricks every subsequent
// 'nestor up'. A dest that a managed dotfile deploys over is refused for the
// same reason (session #113): the next deploy would silently overwrite the
// injected value. dotfileDests is cfg.TemplateDests() — every template dest
// across base and profile layers. An empty dest WITHOUT an error is an
// explicit skip.
func promptInjectTarget(name string, dotfileDests []string, in io.Reader, out io.Writer) (dest, pattern string, err error) {
	scanner := bufio.NewScanner(in)
	fmt.Fprintf(out, "inject into which file? (path, or blank to cancel): ")
	if !scanner.Scan() {
		return "", "", nil
	}
	dest = strings.TrimSpace(scanner.Text())
	if dest == "" {
		return "", "", nil
	}
	if _, resolveErr := pathutil.ResolveHome(dest, promptInjectHome()); resolveErr != nil {
		fmt.Fprintf(out, "nestor: refusing inject target %s: %v\n", dest, resolveErr)
		return "", "", fmt.Errorf("invalid inject target %q: %w", dest, resolveErr)
	}
	// Same reason as session #112's tilde rule: a dest that corrupts on every
	// 'up' must be refused here instead of fossilized in nestor.yml. Nestor's
	// own config file is exactly that: injecting into nestor.yml rewrites the
	// config with a rendered secret line and bricks the next load.
	if isLiveConfigPath(dest, promptInjectHome()) {
		fmt.Fprintf(out, "nestor: refusing inject target %s: it is nestor's own config file\n", dest)
		return "", "", fmt.Errorf("invalid inject target %q: injecting into nestor's config file is not allowed", dest)
	}
	// A managed dotfile dest loses the injected value on the next deploy:
	// templates render with no secret data, so the overwrite is silent.
	// The dotfile side of this pair is refused in config validate() and in
	// addDotfile; this is the inject side (session #113). The comparison
	// uses the same home ResolveHome above validated against — an unresolvable
	// declared target is an error, never a silent miss (collidesWithInjectTarget).
	home := promptInjectHome()
	collides, collideErr := collidesWithInjectTarget(dest, dotfileDests, home)
	if collideErr != nil {
		fmt.Fprintf(out, "nestor: refusing inject target %s: %v\n", dest, collideErr)
		return "", "", fmt.Errorf("invalid inject target %q: %w", dest, collideErr)
	}
	if collides {
		fmt.Fprintf(out, "nestor: refusing inject target %s: it is a managed dotfile destination — the next deploy overwrites the injected value\n", dest)
		return "", "", fmt.Errorf("invalid inject target %q: injecting into a managed dotfile destination is not allowed", dest)
	}
	defaultPattern := fmt.Sprintf("%s: {{.%s}}", name, name)
	fmt.Fprintf(out, "template pattern for %s (default %q): ", dest, defaultPattern)
	if !scanner.Scan() {
		return dest, defaultPattern, nil
	}
	pattern = strings.TrimSpace(scanner.Text())
	if pattern == "" {
		pattern = defaultPattern
	}
	return dest, pattern, nil
}

// collidesWithInjectTarget reports whether dest is one of the declared
// secret inject targets, compared in the canonical shape (SamePath). A
// tilde-declared target the given home cannot resolve is an error, not a
// miss: with the home lookup failing, CanonicalDest collapses "~/.config/..."
// against the working directory, so an absolute-spelled add of the very file
// the config injects into compared unequal and the guard silently let a
// mapping through that every later deploy overwrites (probed 2026-11-04).
// Refusing the comparison loudly mirrors the injector's own ResolveHome
// contract — the target can't be validated, so nothing that touches it may
// proceed.
func collidesWithInjectTarget(dest string, targets []string, home string) (bool, error) {
	for _, target := range targets {
		if strings.HasPrefix(target, "~") {
			if _, resolveErr := pathutil.ResolveHome(target, home); resolveErr != nil {
				return false, fmt.Errorf("cannot compare dest with declared inject target %s: %w", target, resolveErr)
			}
		}
		if pathutil.SamePath(dest, target, home) {
			return true, nil
		}
	}
	return false, nil
}

// isLiveConfigPath reports whether dest refers to this nestor's live config
// file: the XDG location (pathutil.IsSelfInject) or wherever --config points.
// Both expanded and absolute forms are compared so a relative dest typed at
// a prompt still collides. Existing paths are also compared by file identity
// after expanding supported ~/... spellings, so a hard-link alias cannot
// bypass the guard. Shared by the add-dotfile and add-secret prompts (session #113).
func isLiveConfigPath(dest, home string) bool {
	if pathutil.IsSelfInject(dest, home) {
		return true
	}
	if live := configPath(); live != "" {
		if pathutil.CanonicalDest(dest, home) == pathutil.CanonicalDest(live, home) {
			return true
		}
		destStatPath := pathutil.ExpandHome(dest, home)
		liveStatPath := pathutil.ExpandHome(live, home)
		destInfo, destErr := os.Stat(destStatPath)
		liveInfo, liveErr := os.Stat(liveStatPath)
		return destErr == nil && liveErr == nil && os.SameFile(destInfo, liveInfo)
	}
	return false
}

// templateSrcOwners returns the dests of every template (base and every
// profile) whose src resolves to tmplPath. Relative srcs resolve against
// sourceDir, the same rule the deployer applies.
func templateSrcOwners(cfg *config.Config, sourceDir, tmplPath string) []string {
	var owners []string
	want := filepath.Clean(tmplPath)
	collect := func(ts []config.Template) {
		for _, t := range ts {
			src := t.Src
			if !filepath.IsAbs(src) {
				src = filepath.Join(sourceDir, src)
			}
			if filepath.Clean(src) == want {
				owners = append(owners, t.Dest)
			}
		}
	}
	collect(cfg.Dotfiles.Templates)
	for _, p := range cfg.Profiles {
		collect(p.Dotfiles)
	}
	return owners
}

// hasOtherOwner reports whether any owner dest is a different file than dest.
// ownsSrc reports whether dest is among owners (the same file, any spelling).
func ownsSrc(owners []string, dest, home string) bool {
	for _, o := range owners {
		if o == dest || pathutil.SamePath(o, dest, home) {
			return true
		}
	}
	return false
}

func hasOtherOwner(owners []string, dest, home string) bool {
	for _, o := range owners {
		if o != dest && !pathutil.SamePath(o, dest, home) {
			return true
		}
	}
	return false
}

// writeConfig writes the config back to disk preserving YAML formatting.
// The write is durable (temp file + fsync + rename): a crash or full disk
// mid-write leaves the previous config intact instead of a truncated,
// unparseable YAML file that bricks every later command.
//
// The config is validated first: a shape Load() refuses would brick every
// later command, so writeConfig refuses it loudly and leaves the file as it
// was — the same belt import (2026-10-27) and sync (2026-10-30) carry.
func writeConfig(path string, cfg *config.Config) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("refusing to write %s: %w", path, err)
	}
	data, err := config.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return fsutil.WriteFileSync(path, data, 0644)
}
