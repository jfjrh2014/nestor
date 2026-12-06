package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jfjrh2014/nestor/internal/config"
	"github.com/jfjrh2014/nestor/internal/dotfiles"
	"github.com/jfjrh2014/nestor/internal/fsutil"
	"github.com/jfjrh2014/nestor/internal/importer"
	"github.com/jfjrh2014/nestor/internal/packages"
	"github.com/jfjrh2014/nestor/internal/pathutil"
	"github.com/jfjrh2014/nestor/internal/platform"
	"github.com/jfjrh2014/nestor/internal/ui"
	"github.com/spf13/cobra"
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Capture current machine state into nestor.yml",
	Long: `Scans your machine for installed packages and common dotfiles,
then generates or updates nestor.yml to match the live state.
Useful for bootstrapping nestor from an existing setup.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSync(cmd.Context())
	},
}

func init() {
	syncCmd.Flags().StringVarP(&syncProfileFlag, "profile", "p", "", "capture scanned items into a named profile instead of the common sections")
	rootCmd.AddCommand(syncCmd)
}

// syncProfileFlag names the profile that 'nestor sync --profile' captures
// scanned packages and dotfiles into.
var syncProfileFlag string

func runSync(ctx context.Context) error {
	return runSyncOut(ctx, syncProfileFlag, os.Stdout)
}

func runSyncOut(ctx context.Context, profileName string, w io.Writer) error {
	p := ui.New(w)

	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return fmt.Errorf("sync: home directory: %w", homeErr)
	}
	if home == "" {
		return fmt.Errorf("sync: home directory is empty")
	}

	// A profile capture needs an existing, valid profile to land in: sync
	// must never invent config sections the user did not declare, and the
	// error has to fire BEFORE any scanning so a typo costs nothing.
	if profileName != "" {
		path := configPath()
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("sync --profile %s: no config at %s — run 'nestor sync' without --profile first to create one", profileName, path)
		}
		pre, err := config.Load(path)
		if err != nil {
			return fmt.Errorf("sync --profile %s: %w", profileName, err)
		}
		if !pre.ValidProfile(profileName) {
			return fmt.Errorf("sync: unknown profile %q — define profiles.%s in %s first", profileName, profileName, path)
		}
	}

	// Detect platform
	p.Header("platform")
	plat, err := platform.Detect()
	if err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	p.OK(fmt.Sprintf("os=%s arch=%s pkgmgr=%s", plat.OS, plat.Arch, plat.PackageManager))

	// Build config from live state
	cfg := &config.Config{
		Version: 1,
		Packages: config.Packages{
			Common: []string{},
		},
		Dotfiles: config.Dotfiles{
			Source:    "",
			Strategy:  "copy",
			Templates: []config.Template{},
		},
		Secrets: config.Secrets{
			Provider: "env",
			Mappings: []config.Mapping{},
		},
		Shells: config.Shells{
			Default: "bash",
			Plugins: []string{},
		},
		Profiles: map[string]config.Profile{},
	}

	// Scan packages
	p.Header("packages")
	foundPkgs := scanPackages(plat.PackageManager)
	if len(foundPkgs) > 0 {
		cfg.Packages.Common = foundPkgs
		p.OK(fmt.Sprintf("found %d packages", len(foundPkgs)))
	} else {
		p.Info("no packages detected")
	}

	// Scan dotfiles
	p.Header("dotfiles")
	defaultSourceDir := config.DefaultDotfilesSource()
	cfg.Dotfiles.Source = defaultSourceDir

	foundDots := scanDotfiles(home)
	if len(foundDots) > 0 {
		cfg.Dotfiles.Templates = foundDots
		p.OK(fmt.Sprintf("found %d common dotfiles", len(foundDots)))
	} else {
		p.Info("no common dotfiles found in home dir")
	}

	// Write config
	p.Header("config")
	outPath := configPath()

	// Load the existing config before replacing it. A load failure is fatal:
	// sync is about to overwrite this file, and silently discarding a config
	// we failed to parse would destroy hand-maintained mappings over one typo.
	existing, existingErr := loadExistingForSync(outPath)
	if existingErr != nil {
		return existingErr
	}
	if existing != nil {
		p.Warn(fmt.Sprintf("config already exists at %s — merging", outPath))
		// A scanned dotfile whose dest is a declared secret inject target (base
		// or profile layer) or this nestor's live config must not be merged:
		// deploying the template overwrites the injected value (templates render
		// with no secret data) or rewrites the config driving the run — the same
		// corruption validate() refuses at load time. The capture-side skip maps
		// only know base template dests, so an inject-target dest sailed through
		// the merge and landed in the config unvalidated (probed with the pre-fix
		// binary: sync reported success, then every config-loading command
		// refused nestor's own sync output until the user hand-edited it).
		kept := make([]config.Template, 0, len(foundDots))
		for _, t := range foundDots {
			if isLiveConfigPath(t.Dest, home) ||
				pathutil.IsManagedDotfileDest(t.Dest, existing.InjectTargetDests(), home) {
				p.Warn(fmt.Sprintf("skipping dotfile %s (dest %s): declared secret inject target — capturing it would let 'nestor up' overwrite the injected value", t.Src, t.Dest))
				continue
			}
			kept = append(kept, t)
		}
		foundDots = kept
		mergeSource := existing.Dotfiles.Source
		if mergeSource == "" {
			mergeSource = defaultSourceDir
		}
		foundDots = uniqueScanSrcs(existing, profileName, foundDots, home, mergeSource)
		skippedBase := applyScanToConfig(existing, profileName, foundPkgs, foundDots, home)
		if skippedBase > 0 {
			p.Info(fmt.Sprintf("skipped %d base-managed item(s) already in the common sections (profiles hold machine-specific extras only)", skippedBase))
		}
		// Preserve the freshly-computed source dir if the existing config has
		// none — otherwise the merged config points at templates with no source.
		if existing.Dotfiles.Source == "" {
			existing.Dotfiles.Source = defaultSourceDir
		}
		cfg = existing
	}

	// Materialize detected dotfiles as templates in the resolved source dir. This
	// runs AFTER the merge so it uses the effective source (existing custom or
	// default), not always the default — otherwise templates land in the wrong
	// place when the existing config has a custom source, and `nestor up` fails
	// with CheckSrcMissing for every newly-detected dotfile.
	if len(foundDots) > 0 {
		effectiveSource := cfg.Dotfiles.Source
		if effectiveSource == "" {
			effectiveSource = defaultSourceDir
		}
		if err := os.MkdirAll(effectiveSource, 0o755); err != nil {
			return fmt.Errorf("sync: create source dir: %w", err)
		}
		copied, skipped, copyErr := copyDotfileTemplates(home, effectiveSource, foundDots)
		if copyErr != nil {
			p.Warn(fmt.Sprintf("dotfile copy: %v", copyErr))
		}
		if copied > 0 {
			p.OK(fmt.Sprintf("copied %d template(s) into %s", copied, effectiveSource))
		}
		if skipped > 0 {
			p.Info(fmt.Sprintf("kept %d existing template(s) (not re-copied)", skipped))
		}
	}

	// Validate the merged config before it replaces the file — the same belt
	// the import merge carries. Every config-writing path must refuse the
	// merge product the next Load would refuse: a merge that passes the skip
	// logic but fails validate must leave the existing file byte-for-byte
	// intact, not land a config that bricks the next command.
	if err := writeValidatedConfig(cfg, outPath); err != nil {
		return err
	}
	if profileName != "" {
		p.OK(fmt.Sprintf("config written to %s (scanned items captured into profile %s)", outPath, profileName))
	} else {
		p.OK(fmt.Sprintf("config written to %s", outPath))
	}

	return nil
}

// applyScanToConfig merges scanned packages and dotfiles into cfg, targeting
// the named profile's sections when profileName is set ("" = the common
// sections, the historical behavior). Profile capture is what makes
// 'nestor diff --profile X' advice converge: its "extra" items are machine
// specific, and steering them into common would deploy them everywhere.
//
// Base-managed items (common packages, base dotfile dests) are common by
// definition: capturing them into a profile would double-deploy them on this
// machine (profile entries deploy after base, so the profile copy wins) and
// mis-file shared state as machine-specific. They are skipped and counted;
// the return value is the number of skipped items so the capture never looks
// like it silently swallowed anything.
func applyScanToConfig(cfg *config.Config, profileName string, foundPkgs []string, foundDots []config.Template, home string) int {
	if profileName != "" {
		basePkgs := make(map[string]bool, len(cfg.Packages.Common))
		for _, p := range cfg.Packages.Common {
			basePkgs[p] = true
		}
		// Keyed on the canonical shape: a base entry spelled with "~" and a
		// scan result spelled absolute are the same file and must dedup.
		// Canonical, not ExpandHome-only: an ExpandHome key left a
		// "./"-spelled scan result of a base dest as a different key, so the
		// same file was captured into the profile as base (skipped once, with
		// "./.bashrc" ALSO merged in as an extra) — double-deploying it and
		// mutating the scan's declared shape (probed 2026-11-08). Same
		// canonical rule every other dest identity map keys on (2026-11-01).
		baseDests := make(map[string]bool, len(cfg.Dotfiles.Templates))
		for _, t := range cfg.Dotfiles.Templates {
			baseDests[pathutil.CanonicalDest(t.Dest, home)] = true
		}
		skipped := 0
		extraPkgs := make([]string, 0, len(foundPkgs))
		for _, p := range foundPkgs {
			if basePkgs[p] {
				skipped++
				continue
			}
			extraPkgs = append(extraPkgs, p)
		}
		extraDots := make([]config.Template, 0, len(foundDots))
		for _, t := range foundDots {
			if baseDests[pathutil.CanonicalDest(t.Dest, home)] {
				skipped++
				continue
			}
			extraDots = append(extraDots, t)
		}
		prof := cfg.Profiles[profileName]
		prof.Packages = mergeStrings(prof.Packages, extraPkgs)
		prof.Dotfiles = mergeDotfiles(prof.Dotfiles, extraDots, home)
		cfg.Profiles[profileName] = prof
		return skipped
	}
	cfg.Packages.Common = mergeStrings(cfg.Packages.Common, foundPkgs)
	cfg.Dotfiles.Templates = mergeDotfiles(cfg.Dotfiles.Templates, foundDots, home)
	return 0
}

// writeValidatedConfig validates cfg, serializes it and replaces the file at
// path durably. A validation failure leaves any existing file byte-for-byte
// intact — sync must never land a config the next config.Load refuses.
func writeValidatedConfig(cfg *config.Config, path string) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("sync: merged config is invalid, refusing to overwrite %s: %w", path, err)
	}
	data, err := config.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	if err := fsutil.WriteFileSync(path, data, 0o644); err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	return nil
}

// loadExistingForSync returns the parsed existing config at path, or nil when
// no file exists there yet. Any other read or parse error is returned: sync
// is about to overwrite the file, so refusing to proceed is the only safe
// answer — proceeding would silently discard the user's hand-maintained config.
func loadExistingForSync(path string) (*config.Config, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("sync: checking existing config: %w", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, fmt.Errorf("sync: existing config at %s is invalid, refusing to overwrite: %w", path, err)
	}
	return cfg, nil
}

// commonDotfiles to look for in $HOME.
var commonDotfiles = []struct {
	name string
	dest string
}{
	{".bashrc", "~/.bashrc"},
	{".zshrc", "~/.zshrc"},
	{".gitconfig", "~/.gitconfig"},
	{".tmux.conf", "~/.tmux.conf"},
	{".vimrc", "~/.vimrc"},
	{".config/nvim/init.vim", "~/.config/nvim/init.vim"},
}

// devPackageCandidates maps package managers to common dev tools to probe for.
var devPackageCandidates = map[string][]string{
	"apt":    {"git", "curl", "wget", "vim", "neovim", "tmux", "jq", "ripgrep", "fd-find", "bat", "fzf", "zsh", "build-essential"},
	"brew":   {"git", "curl", "wget", "vim", "neovim", "tmux", "jq", "ripgrep", "fd", "bat", "fzf", "zsh"},
	"dnf":    {"git", "curl", "wget", "vim", "tmux", "jq", "ripgrep", "fd-find", "bat", "fzf", "zsh"},
	"pacman": {"git", "curl", "wget", "vim", "neovim", "tmux", "jq", "ripgrep", "fd", "bat", "fzf", "zsh"},
	"snap":   {"git"},
}

func scanPackagesSpecs(pkgMgr string, check packages.IsInstalledFunc) []packages.Spec {
	candidates, ok := devPackageCandidates[pkgMgr]
	if !ok {
		return nil
	}

	found := []packages.Spec{}
	for _, name := range candidates {
		s := packages.ParseSpec(name, pkgMgr)
		ok, err := check(s)
		if err != nil || !ok {
			continue
		}
		found = append(found, s)
	}
	return found
}

// scanPackages returns the names of the dev-package candidates that are
// installed, via the same backend probe `up` and `diff` use.
func scanPackages(pkgMgr string) []string {
	specs := scanPackagesSpecs(pkgMgr, packages.IsInstalled)
	names := make([]string, 0, len(specs))
	for _, s := range specs {
		names = append(names, s.Name)
	}
	return names
}

// scanDotfiles records each common dotfile found under home. The captured
// file is the user's real dotfile, not a template: naming every src
// <name>.tmpl made 'up' render it, so a .bashrc alias with docker's
// --format '{{.Names}}' failed with "nil data; no entry for key" and never
// deployed (probed 2026-11-24). Same rule as 'add dotfile' (2026-11-23):
// keep <name>.tmpl only when the content renders back to itself, otherwise
// record a plain copy under the file's own name. A file that cannot be read
// keeps the .tmpl name; the copy step reports the read error.
func scanDotfiles(home string) []config.Template {
	templates := []config.Template{}
	for _, d := range commonDotfiles {
		fullPath := filepath.Join(home, d.name)
		if _, err := os.Stat(fullPath); err == nil {
			src := d.name + ".tmpl"
			if data, readErr := os.ReadFile(fullPath); readErr == nil && !dotfiles.RendersToItself(data) {
				src = importer.PlainSrc(d.name)
			}
			templates = append(templates, config.Template{
				Src:  src,
				Dest: d.dest,
			})
		}
	}
	return templates
}

// uniqueScanSrcs gives each scanned dotfile that will be merged a template
// src no other file uses. Scan names srcs <name>.tmpl, so a config that
// already backs a different dest with that name (a ZDOTDIR user's
// ~/.config/zsh/.zshrc on .zshrc.tmpl) got the scanned ~/.zshrc recorded on
// the same src; the copy step then "kept existing template" and the next
// 'nestor up' deployed the ZDOTDIR file over ~/.zshrc (probed 2026-11-14:
// sync exit 0, diff said "run 'nestor up' to fix"). Same rule 'add dotfile'
// (2026-11-12) and import (2026-11-13) follow: a taken name falls through to
// the first <base>-N.tmpl that is unclaimed and not an orphan on disk.
// Entries whose dest is already declared in the target layer are left
// alone; the merge dedups them.
func uniqueScanSrcs(cfg *config.Config, profileName string, found []config.Template, home, sourceDir string) []config.Template {
	declared := map[string]bool{}
	for _, t := range cfg.Dotfiles.Templates {
		declared[pathutil.CanonicalDest(t.Dest, home)] = true
	}
	if profileName != "" {
		for _, t := range cfg.Profiles[profileName].Dotfiles {
			declared[pathutil.CanonicalDest(t.Dest, home)] = true
		}
	}
	owners := map[string]string{}
	claim := func(t config.Template) {
		k := filepath.Clean(t.Src)
		if _, ok := owners[k]; !ok {
			owners[k] = pathutil.CanonicalDest(t.Dest, home)
		}
	}
	for _, t := range cfg.Dotfiles.Templates {
		claim(t)
	}
	for _, p := range cfg.Profiles {
		for _, t := range p.Dotfiles {
			claim(t)
		}
	}
	out := make([]config.Template, 0, len(found))
	for _, t := range found {
		dest := pathutil.CanonicalDest(t.Dest, home)
		if declared[dest] {
			out = append(out, t)
			continue
		}
		if owner, ok := owners[filepath.Clean(t.Src)]; ok && owner != dest {
			for n := 2; ; n++ {
				// NumberedSrc keeps the src's kind: a plain capture stays
				// plain (.bashrc-2), a template stays .tmpl (.zshrc-2.tmpl).
				cand := importer.NumberedSrc(t.Src, n)
				owner, ok := owners[filepath.Clean(cand)]
				if ok && owner != dest {
					continue
				}
				if !ok {
					// Unclaimed but present: an orphan of unknown content,
					// which the copy step would keep instead of this file.
					if _, err := os.Lstat(filepath.Join(sourceDir, cand)); err == nil {
						continue
					}
				}
				t.Src = cand
				break
			}
		}
		claim(t)
		out = append(out, t)
	}
	return out
}

// copyDotfileTemplates materializes detected dotfiles as template files in the
// source dir, so the generated config points at files that actually exist. A
// template's Src (e.g. ".bashrc.tmpl") is mapped back to the detected file
// (".bashrc") in the home dir. Returns the number of files copied and skipped.
//
// Templates that already exist in the source dir are left untouched: after a
// first sync they are the user's working copies (edited, merged, secret
// templated), and the live home file drifts from them the moment either side
// changes. Re-copying would silently destroy those edits on every re-sync.
func copyDotfileTemplates(home, sourceDir string, templates []config.Template) (int, int, error) {
	copied := 0
	skipped := 0
	var firstErr error
	for _, t := range templates {
		// Read the file the template backs from its dest, not from the src
		// name: uniqueScanSrcs may have renamed the src (.zshrc-2.tmpl), and
		// home+".zshrc-2" is not the scanned file.
		src := pathutil.ExpandHome(t.Dest, home)
		dest := filepath.Join(sourceDir, t.Src)
		if _, err := os.Stat(dest); err == nil {
			skipped++
			continue
		}
		if err := copyFileSynced(src, dest); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		copied++
	}
	return copied, skipped, firstErr
}

// copyFileSynced copies src to dest through fsutil.CopyFileSync (durable
// temp+fsync+rename), preserving file mode.
func copyFileSynced(src, dest string) error {
	return fsutil.CopyFileSync(src, dest)
}

// mergeStrings appends items from src to dst that are not already present,
// preserving original order. Returns dst if src is empty.
func mergeStrings(dst, src []string) []string {
	if len(src) == 0 {
		return dst
	}
	seen := map[string]bool{}
	for _, s := range dst {
		seen[s] = true
	}
	for _, s := range src {
		if !seen[s] {
			dst = append(dst, s)
			seen[s] = true
		}
	}
	return dst
}

// mergeDotfiles appends templates from src to dst whose Dest is not already
// present, preserving original order. Returns dst if src is empty. Dests are
// compared in the expanded shape (home resolves "~" forms): "~/.bashrc" and
// the absolute form are the same file, and merging both spellings leaves two
// templates deploying to one dest last-wins.
func mergeDotfiles(dst, src []config.Template, home string) []config.Template {
	if len(src) == 0 {
		return dst
	}
	seen := map[string]bool{}
	for _, t := range dst {
		seen[pathutil.CanonicalDest(t.Dest, home)] = true
	}
	for _, t := range src {
		key := pathutil.CanonicalDest(t.Dest, home)
		if !seen[key] {
			dst = append(dst, t)
			seen[key] = true
		}
	}
	return dst
}
