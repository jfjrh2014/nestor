package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/jfjrh2014/nestor/internal/config"
	"github.com/jfjrh2014/nestor/internal/dotfiles"
	"github.com/jfjrh2014/nestor/internal/packages"
	"github.com/jfjrh2014/nestor/internal/pathutil"
	"github.com/jfjrh2014/nestor/internal/platform"
	"github.com/jfjrh2014/nestor/internal/secrets"
	"github.com/jfjrh2014/nestor/internal/shell"
	"github.com/jfjrh2014/nestor/internal/snapshot"
	"github.com/jfjrh2014/nestor/internal/ui"
	"github.com/spf13/cobra"
)

var upProfileFlag string

// snapshotKeepDefault is the number of recent snapshots `nestor up` retains
// after each run. Older snapshots are pruned automatically to stop the
// snapshot dir growing unboundedly across many runs.
const snapshotKeepDefault = 10

var upCmd = &cobra.Command{
	Use:   "up",
	Short: "Bootstrap your dev environment from nestor.yml",
	Long: `Detects your OS, installs packages, deploys dotfiles,
injects secrets, configures your shell, and runs post-install hooks. One command, full setup.

Use --profile to layer a named profile's packages on top of the base config.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runUp(ctxWithProfile(cmd))
	},
}

func init() {
	upCmd.Flags().StringVarP(&upProfileFlag, "profile", "p", "", "apply a named profile (extra packages)")
	rootCmd.AddCommand(upCmd)
}

func ctxWithProfile(cmd *cobra.Command) context.Context {
	ctx := cmd.Context()
	if upProfileFlag != "" {
		ctx = context.WithValue(ctx, profileKey{}, upProfileFlag)
	}
	return ctx
}

type profileKey struct{}

func runUp(ctx context.Context) error {
	return runUpOut(ctx, os.Stdout)
}

// runUpOut is runUp writing to w. Per-item failures (a package, a dotfile, a
// secret target, a shell plugin) are reported where they happen and do not
// fail the command, but they are tallied so the result line never claims a
// clean "environment is up" after something failed.
func runUpOut(ctx context.Context, w io.Writer) error {
	p := ui.New(w)
	var failures []string
	noteFailed := func(n int, what string) {
		if n > 0 {
			failures = append(failures, fmt.Sprintf("%d %s", n, what))
		}
	}

	path := configPath()
	p.Info(fmt.Sprintf("loading config from %s", path))

	cfg, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("up: %w", err)
	}

	p.OK(fmt.Sprintf("config v%d loaded", cfg.Version))
	p.Detail("dotfiles strategy", cfg.Dotfiles.Strategy)

	// resolve profile
	profileName, _ := ctx.Value(profileKey{}).(string)
	if profileName != "" {
		if !cfg.ValidProfile(profileName) {
			return fmt.Errorf("unknown profile: %s", profileName)
		}
		p.OK(fmt.Sprintf("profile: %s", profileName))
		p.Detail("profile packages", fmt.Sprintf("%d", len(cfg.ProfilePackages(profileName))))
	}

	// Step 1: detect platform
	p.Header("platform")
	plat, err := platform.Detect()
	if err != nil {
		p.Warn(err.Error())
	} else {
		p.OK("platform detected")
	}
	p.Detail("os", plat.OS)
	p.Detail("arch", plat.Arch)
	p.Detail("package manager", plat.PackageManager)

	// Step 2: install packages (base + profile extras)
	p.Header("packages")
	resolver := packages.Resolver{
		Common: cfg.Packages.Common,
		Lists: map[string][]string{
			"macos": cfg.Packages.MacOS,
			"linux": cfg.Packages.Linux,
			"wsl":   cfg.Packages.WSL,
		},
	}
	resolved := resolver.Resolve(plat.OS)
	resolved = append(resolved, cfg.ProfilePackages(profileName)...)

	specs := make([]packages.Spec, 0, len(resolved))
	for _, raw := range resolved {
		specs = append(specs, packages.ParseSpec(raw, plat.PackageManager))
	}

	if len(specs) == 0 {
		p.Info("no packages declared")
	} else {
		p.Info(fmt.Sprintf("installing %d packages", len(specs)))
		results := packages.InstallAll(specs, plat.PackageManager)
		installed, skipped, failedCount := 0, 0, 0
		for _, r := range results {
			switch r.Status {
			case packages.StatusInstalled:
				installed++
				p.OK(r.Spec.Name)
			case packages.StatusAlreadyInstalled:
				skipped++
			case packages.StatusError:
				failedCount++
				p.Error(fmt.Sprintf("%s: %v", r.Spec.Name, r.Err))
			}
		}
		p.Info(fmt.Sprintf("%d installed, %d already present, %d failed", installed, skipped, failedCount))
		noteFailed(failedCount, "package(s)")
	}

	// Step 3: snapshot existing dotfiles before overwriting
	home, _ := os.UserHomeDir()
	destPaths := snapshotDestPaths(cfg, profileName, home)
	if len(destPaths) > 0 {
		snap, err := snapshot.Create(destPaths)
		if err != nil {
			p.Warn(fmt.Sprintf("snapshot failed (non-fatal): %v", err))
		} else if len(snap.Files) > 0 {
			p.OK(fmt.Sprintf("snapshot created (%d files backed up)", len(snap.Files)))
		}
		// Prune to a sane history regardless of snapshot outcome so the
		// snapshot dir does not grow unboundedly across many `up` runs.
		if removed, perr := snapshot.Prune(snapshotKeepDefault); perr == nil && len(removed) > 0 {
			p.Info(fmt.Sprintf("pruned %d old snapshot(s)", len(removed)))
		}
	}

	// Step 4: deploy dotfiles
	p.Header("dotfiles")
	if len(cfg.Dotfiles.Templates) == 0 && len(cfg.ProfileDotfiles(profileName)) == 0 && len(cfg.Dotfiles.PrivateDirs) == 0 {
		p.Info("no templates declared")
	} else {
		strategy := dotfiles.Strategy(cfg.Dotfiles.Strategy)
		if strategy == "" {
			strategy = dotfiles.StrategyCopy
		}
		source := cfg.Dotfiles.Source
		if source == "" {
			source = config.DefaultDotfilesSource()
		}

		temps := make([]dotfiles.Template, 0, len(cfg.Dotfiles.Templates))
		for _, t := range cfg.Dotfiles.Templates {
			temps = append(temps, dotfiles.Template{Src: t.Src, Dest: t.Dest})
		}

		// Layer profile-specific dotfiles on top. A profile dest that equals
		// a base dest is a deliberate per-profile override: warn so it is
		// never silent, and keep the profile template LAST so it deploys
		// after (and wins over) the base one.
		profileTemps := cfg.ProfileDotfiles(profileName)
		if len(profileTemps) > 0 {
			p.OK(fmt.Sprintf("profile %s: %d extra dotfiles", profileName, len(profileTemps)))
			for _, dest := range profileDotfileCollisions(cfg.Dotfiles.Templates, profileTemps, home) {
				p.Warn(fmt.Sprintf("profile %s dotfile %s overrides the base template — profile deploys last and wins", profileName, dest))
			}
			for _, t := range profileTemps {
				temps = append(temps, dotfiles.Template{Src: t.Src, Dest: t.Dest})
			}
		}

		p.Info(fmt.Sprintf("deploying %d templates (%s strategy)", len(temps), strategy))

		// Engine guard: hand the deployer the absolute paths it must never
		// write — declared inject targets and this nestor's live config.
		// Validation refuses the collision, but a hand-edited config reaches
		// the engine unrefused: this is the last line of defense (mirrors
		// injectOne's self-inject guard).
		var protected []string
		for _, dest := range cfg.InjectTargetDests() {
			if resolved, err := pathutil.ResolveHome(dest, home); err == nil && resolved != "" {
				protected = append(protected, pathutil.CanonicalDest(resolved, home))
			}
		}
		if live := configPath(); live != "" {
			protected = append(protected, pathutil.CanonicalDest(live, home))
		}

		deployer := dotfiles.Deployer{
			Strategy: strategy, Source: source, ProtectedDests: protected,
			PrivateDirs: cfg.Dotfiles.PrivateDirs,
		}
		privateDirErrors := deployer.EnsurePrivateDirectories()
		for _, err := range privateDirErrors {
			p.Error(err.Error())
		}
		noteFailed(len(privateDirErrors), "private directory(s)")
		results := deployer.DeployAll(temps)

		deployed, failedCount := 0, 0
		for _, r := range results {
			switch r.Status {
			case dotfiles.StatusDeployed:
				deployed++
				p.OK(r.Template.Dest)
			case dotfiles.StatusError:
				failedCount++
				p.Error(fmt.Sprintf("%s: %v", r.Template.Dest, r.Err))
			}
		}
		p.Info(fmt.Sprintf("%d deployed, %d failed", deployed, failedCount))
		noteFailed(failedCount, "dotfile(s)")
	}

	// Step 5: inject secrets (base + profile layer)
	p.Header("secrets")
	profileSecrets := cfg.ProfileSecretMappings(profileName)
	if !hasSecrets(cfg.Secrets.Mappings, profileSecrets) {
		p.Info("no secrets declared")
	} else {
		prov, err := secrets.NewProvider(cfg.Secrets.Provider)
		if err != nil {
			p.Error(fmt.Sprintf("provider %s: %v", cfg.Secrets.Provider, err))
			noteFailed(1, "secrets provider")
		} else {
			// Merge base + profile secret mappings
			allMappings := make([]secrets.Mapping, 0, len(cfg.Secrets.Mappings)+len(profileSecrets))
			for _, m := range cfg.Secrets.Mappings {
				allMappings = append(allMappings, secrets.Mapping{Key: m.Key, Inject: m.Inject})
			}
			if len(profileSecrets) > 0 {
				p.OK(fmt.Sprintf("profile %s: %d extra secrets", profileName, len(profileSecrets)))
				for _, key := range profileSecretCollisions(cfg.Secrets.Mappings, profileSecrets) {
					p.Warn(fmt.Sprintf("profile %s secret %q overrides the base mapping — the profile value resolves over it", profileName, key))
				}
				for _, m := range profileSecrets {
					allMappings = append(allMappings, secrets.Mapping{Key: m.Key, Inject: m.Inject})
				}
			}
			p.Info(fmt.Sprintf("resolving %d secrets via %s", len(allMappings), prov.Name()))
			vals, err := secrets.ResolveAll(prov, allMappings)
			if err != nil {
				p.Error(fmt.Sprintf("resolve: %v", err))
				noteFailed(1, "secret resolution")
			} else {
				results := secrets.InjectAll(vals, allMappings)
				injected, failedCount := 0, 0
				for _, r := range results {
					switch r.Status {
					case secrets.StatusInjected:
						injected++
						p.OK(r.Dest)
					case secrets.StatusError:
						failedCount++
						p.Error(fmt.Sprintf("%s: %v", r.Dest, r.Err))
					}
				}
				p.Info(fmt.Sprintf("%d injected, %d failed", injected, failedCount))
				noteFailed(failedCount, "secret target(s)")
			}
		}
	}

	// Step 6: configure shell
	p.Header("shell")
	noteFailed(configureShell(p, cfg), "shell step(s)")

	if len(cfg.PostInstall) > 0 {
		noteFailed(runPostInstallHooks(ctx, p, w, cfg.PostInstall), "post-install hook(s)")
	}

	p.Header("result")
	if len(failures) > 0 {
		p.Warn(fmt.Sprintf("environment is partly up: %s failed (see above)", strings.Join(failures, ", ")))
	} else {
		p.OK("environment is up")
	}

	return nil
}

// runPostInstallHooks executes configured commands in order through the
// platform shell. Hook failures are reported but do not prevent later hooks
// from running; the caller includes them in the final result tally.
func runPostInstallHooks(ctx context.Context, p *ui.Printer, w io.Writer, commands []string) int {
	p.Header("post-install hooks")
	failed := 0
	for i, command := range commands {
		p.Info(fmt.Sprintf("running hook %d/%d", i+1, len(commands)))
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "cmd.exe", "/C", command)
		} else {
			shellPath := os.Getenv("SHELL")
			if shellPath == "" {
				shellPath = "sh"
			}
			cmd = exec.CommandContext(ctx, shellPath, "-c", command)
		}
		cmd.Stdout = w
		cmd.Stderr = w
		if err := cmd.Run(); err != nil {
			failed++
			p.Error(fmt.Sprintf("hook %d failed: %v", i+1, err))
			continue
		}
		p.OK(fmt.Sprintf("hook %d completed", i+1))
	}
	return failed
}

// hasSecrets reports whether there are any secret mappings to act on,
// combining the base config mappings with profile-layered ones. Provider
// literal is intentionally NOT consulted: an empty/omitted provider is valid
// (it resolves to the env default), so only the mapping count gates the work.
// See session #34 for the prior (... || provider == "") guard bug, and
// session #35 for this same guard surviving in `up` after #34 missed it.
func hasSecrets(base []config.Mapping, profile []config.Mapping) bool {
	return len(base) > 0 || len(profile) > 0
}

// snapshotDestPaths returns the destination paths that should be backed up
// before a dotfile deploy in this run. It combines the base templates with any
// profile-specific templates so that 'nestor rollback' can restore destinations
// overwritten by a --profile deploy, not just the base ones. Deduplicates by
// canonical dest (mixed tilde/absolute spellings of one file are one entry)
// to avoid double-copying a file that appears in both lists.
func snapshotDestPaths(cfg *config.Config, profile, home string) []string {
	all := append([]config.Template{}, cfg.Dotfiles.Templates...)
	all = append(all, cfg.ProfileDotfiles(profile)...)

	seen := make(map[string]bool, len(all))
	out := make([]string, 0, len(all))
	for _, t := range all {
		// Keyed on the canonical shape: a profile dest spelled absolute is
		// the same file as the base tilde spelling (validate deliberately
		// allows base-vs-profile dups), and the raw compare backed it up twice.
		key := pathutil.CanonicalDest(t.Dest, home)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t.Dest)
	}
	return out
}

// profileDotfileCollisions returns the dests declared in both the base
// templates and the profile layer — deliberate per-profile overrides that
// the deploy path resolves in the profile's favor (profile deploys last).
// Compared in the canonical shape: mixed tilde/absolute spellings of one
// file are the same override and must warn.
func profileDotfileCollisions(base, prof []config.Template, home string) []string {
	baseDests := make(map[string]bool, len(base))
	for _, t := range base {
		baseDests[pathutil.CanonicalDest(t.Dest, home)] = true
	}
	var out []string
	for _, t := range prof {
		// Canonical compare: the raw-string key missed a profile dest spelled
		// absolute over a base tilde spelling — same file, override deployed
		// silently, breaking the warn contract this helper exists for.
		if baseDests[pathutil.CanonicalDest(t.Dest, home)] {
			out = append(out, t.Dest)
		}
	}
	return out
}

// profileSecretCollisions returns the keys declared in both the base config
// and the profile layer. ResolveAll is last-write-wins per key, so the
// profile value resolves over the base one — and every base inject target
// then receives the profile's value.
func profileSecretCollisions(base, prof []config.Mapping) []string {
	baseKeys := make(map[string]bool, len(base))
	for _, m := range base {
		baseKeys[m.Key] = true
	}
	var out []string
	for _, m := range prof {
		if baseKeys[m.Key] {
			out = append(out, m.Key)
		}
	}
	return out
}

// configureShell detects the current shell and sets up plugins. GitHub-type
// plugins are cloned shallow and sourced in the shell rc file via an idempotent
// managed block. Named plugins (standalone tools like starship) are skipped.
//
// It returns how many shell steps failed (plugins plus the rc write) so the
// caller's result line can count them.
func configureShell(p *ui.Printer, cfg *config.Config) int {
	currentShell, err := shell.Detect()
	if err != nil {
		p.Info("no shell detected — skipping plugin setup")
		return 0
	}

	if cfg.Shells.Default != "" && cfg.Shells.Default != currentShell {
		p.Detail("configured default", cfg.Shells.Default)
		p.Info(fmt.Sprintf("current shell is %s — skipping default change (manual step)", currentShell))
	} else {
		p.OK(fmt.Sprintf("shell: %s", currentShell))
	}

	if len(cfg.Shells.Plugins) == 0 {
		p.Info("no shell plugins declared")
		return 0
	}

	p.Info(fmt.Sprintf("processing %d shell plugins", len(cfg.Shells.Plugins)))
	results := shell.InstallPlugins(cfg.Shells.Plugins)

	installed, skipped, failedCount := 0, 0, 0
	for _, r := range results {
		switch r.Status {
		case shell.StatusInstalled:
			installed++
			p.OK(r.Plugin.Raw)
		case shell.StatusSkipped:
			skipped++
		case shell.StatusError:
			failedCount++
			p.Error(fmt.Sprintf("%s: %v", r.Plugin.Raw, r.Err))
		}
	}
	p.Info(fmt.Sprintf("%d installed, %d skipped (standalone), %d failed", installed, skipped, failedCount))

	// Write source lines into the rc file (idempotent)
	rcPath := shell.RCFile(currentShell)
	if rcPath == "" {
		p.Info(fmt.Sprintf("no known rc file for %s — skipping source block", currentShell))
		return failedCount
	}

	sourceLines, unresolved := shell.SourceLines(results)
	for _, pl := range unresolved {
		p.Warn(fmt.Sprintf("%s: no entry file found in clone — not added to shell config", pl.Raw))
	}
	if err := shell.WriteSourceBlock(rcPath, sourceLines); err != nil {
		p.Error(fmt.Sprintf("writing source block: %v", err))
		return failedCount + 1
	}
	p.OK(fmt.Sprintf("shell config updated: %s", rcPath))
	return failedCount
}
