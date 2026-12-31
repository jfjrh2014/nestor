// Package secrets resolves and injects secrets from external providers
// (env, 1password, bitwarden, vault) into dotfiles on disk.
package secrets

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jfjrh2014/nestor/internal/fsutil"
	"github.com/jfjrh2014/nestor/internal/pathutil"
)

// Provider resolves a secret key to its plaintext value.
type Provider interface {
	Resolve(key string) (string, error)
	Name() string
}

// cmdOutput abstracts running an external command and capturing its stdout so
// the CLI-backed providers are testable without shelling out to real secret
// managers. The production implementation is execCommand, powered by
// exec.Command; tests swap in a mock that records the commands it was asked
// to run and returns canned stdout.
type cmdOutput interface {
	Output(name string, args ...string) ([]byte, error)
}

// execCommand runs commands via the real os/exec package.
type execCommand struct{}

func (execCommand) Output(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

// cmdOut is the package-level command runner used by the CLI-backed
// providers. It defaults to execCommand; tests swap it via swapCmdOut
// and restore on cleanup.
var cmdOut cmdOutput = execCommand{}

// EnvProvider reads secrets from environment variables.
type EnvProvider struct{}

func (EnvProvider) Name() string { return "env" }

func (EnvProvider) Resolve(key string) (string, error) {
	v := os.Getenv(key)
	if v == "" {
		return "", fmt.Errorf("env: %s not set", key)
	}
	return v, nil
}

// OnePasswordProvider reads secrets via the `op` CLI.
type OnePasswordProvider struct{}

func (OnePasswordProvider) Name() string { return "1password" }

func (OnePasswordProvider) Resolve(key string) (string, error) {
	out, err := cmdOut.Output("op", "read", key)
	if err != nil {
		return "", fmt.Errorf("op read %s: %w", key, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// BitwardenProvider reads secrets via the `bw` CLI.
type BitwardenProvider struct{}

func (BitwardenProvider) Name() string { return "bitwarden" }

func (BitwardenProvider) Resolve(key string) (string, error) {
	out, err := cmdOut.Output("bw", "get", "password", key)
	if err != nil {
		return "", fmt.Errorf("bw get password %s: %w", key, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// VaultProvider reads secrets via HashiCorp Vault's `vault read` CLI.
type VaultProvider struct{}

func (VaultProvider) Name() string { return "vault" }

func (VaultProvider) Resolve(key string) (string, error) {
	// key format: secret/path#field
	parts := strings.SplitN(key, "#", 2)
	path := key
	field := "value"
	if len(parts) == 2 {
		path = parts[0]
		field = parts[1]
	}
	out, err := cmdOut.Output("vault", "read", "-field="+field, path)
	if err != nil {
		return "", fmt.Errorf("vault read %s: %w", key, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// NewProvider picks a provider by name.
func NewProvider(name string) (Provider, error) {
	switch name {
	case "env", "":
		return EnvProvider{}, nil
	case "1password":
		return OnePasswordProvider{}, nil
	case "bitwarden":
		return BitwardenProvider{}, nil
	case "vault":
		return VaultProvider{}, nil
	default:
		return nil, fmt.Errorf("unknown secrets provider: %s", name)
	}
}

// Mapping mirrors the config Mapping struct.
type Mapping struct {
	Key    string
	Inject map[string]string // dest path → template string with {{.key}}
}

// ResolveAll resolves every mapping key and returns a key→value map.
func ResolveAll(p Provider, mappings []Mapping) (map[string]string, error) {
	vals := make(map[string]string, len(mappings))
	for _, m := range mappings {
		v, err := p.Resolve(m.Key)
		if err != nil {
			return nil, fmt.Errorf("secret %s: %w", m.Key, err)
		}
		vals[m.Key] = v
	}
	return vals, nil
}

// InjectAll writes resolved secrets into their target files.
// For each mapping, each inject target's template string gets its {{.key}}
// placeholders replaced with the resolved value, then injected into the dest file.
func InjectAll(vals map[string]string, mappings []Mapping) []InjectResult {
	var results []InjectResult
	for _, m := range mappings {
		val, ok := vals[m.Key]
		if !ok {
			results = append(results, InjectResult{Key: m.Key, Status: StatusError, Err: fmt.Errorf("no resolved value")})
			continue
		}
		for dest, pattern := range m.Inject {
			r := injectOne(m.Key, val, dest, pattern)
			results = append(results, r)
		}
	}
	return results
}

// InjectResult reports the outcome for one injection target.
type InjectResult struct {
	Key    string
	Dest   string
	Status Status
	Err    error
}

// Status of a secret injection.
type Status int

const (
	StatusInjected Status = iota
	StatusError
)

func (s Status) String() string {
	switch s {
	case StatusInjected:
		return "injected"
	case StatusError:
		return "error"
	}
	return "unknown"
}

// IsLiveConfigTarget reports whether dest is the default XDG config or the
// active config path, comparing existing paths by file identity as well as
// spelling so a hard-link alias cannot bypass the live-config guard. It follows
// symlinks for identity checks; write and check callers separately reject a
// symlink at the destination itself.
func IsLiveConfigTarget(dest, live, home string) bool {
	if pathutil.IsSelfInject(dest, home) {
		return true
	}
	if live == "" {
		return false
	}
	destPath := pathutil.CanonicalDest(dest, home)
	livePath := pathutil.CanonicalDest(live, home)
	if destPath == livePath {
		return true
	}
	destInfo, destErr := os.Stat(destPath)
	liveInfo, liveErr := os.Stat(livePath)
	return destErr == nil && liveErr == nil && os.SameFile(destInfo, liveInfo)
}

func injectOne(key, val, dest, pattern string) InjectResult {
	home := currentHome()
	dest, destErr := pathutil.ResolveHome(dest, home)
	if destErr != nil {
		return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: destErr}
	}
	if val == "" {
		return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("resolved value is empty")}
	}

	// Never write through a pre-existing symlink at dest: every write path in
	// this function follows links, so a link left
	// by chezmoi/stow or a hand-made alias would have its TARGET rewritten —
	// and a dangling one would grow a file wherever it points. Refuse loudly;
	// removing or replacing the link is the user's call. Special files are not
	// injection targets either: reading a FIFO can block, and replacing a
	// socket or device with an atomic file write would destroy its endpoint.
	if info, err := os.Lstat(dest); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("dest %q is a symlink; remove it before injecting", dest)}
		}
		if info.IsDir() {
			return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("read dest: %q is a directory", dest)}
		}
		if !info.Mode().IsRegular() {
			return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("dest %q is not a regular file; refusing to inject", dest)}
		}
	}

	// Never inject into nestor's own config file: the append/rewrite paths
	// below would leave a rendered "key: value" line in nestor.yml, and the
	// next Load would brick every command. The guard covers both the XDG
	// location (pathutil.IsSelfInject) and the live config path wherever
	// --config points: a config run with -c that declares its own file as
	// an inject target would otherwise be rewritten on every 'nestor up'
	// (validation only knows the XDG shape). Config validation refuses that
	// mapping too; the guard here also covers configs written by hand or by
	// an older nestor that never validated. ConfigPathFn is a test seam.
	live := configPathFn()
	if IsLiveConfigTarget(dest, live, home) {
		return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("dest %q is nestor's own config file; refusing to inject into it", dest)}
	}

	// Create dest dir if needed.
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("mkdir: %w", err)}
	}

	// Resolve the placeholder(s) to produce the new line. We support both the
	// literal {{.Key}} form and the named {{.<key>}} form so a single pattern
	// works regardless of how the user wrote the placeholder.
	resolved := strings.ReplaceAll(pattern, "{{.Key}}", val)
	resolved = strings.ReplaceAll(resolved, "{{."+key+"}}", val)

	data, readErr := os.ReadFile(dest)
	if readErr != nil && !os.IsNotExist(readErr) {
		// A dest that exists but can't be read — a mode-000 file, a
		// directory at the path, an I/O error — must not fall into the
		// append branch: the whole-file rewrite below would replace every
		// user line with a single injected line (probed: mode-000 hosts.yml
		// came back append-only), or fail far away at the rename with a
		// cryptic "file exists" (EISDIR). Refuse loudly with dest untouched;
		// a missing dest stays the first-run append shape.
		return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("read dest: %w", readErr)}
	}
	if readErr == nil && len(data) > 0 {
		content := string(data)

		// Case 1: the literal pattern is still in the file (first injection
		// against a template that still carries its placeholder).
		if strings.Contains(content, pattern) {
			content = strings.ReplaceAll(content, pattern, resolved)
			perm, err := fsutil.WritePerm(dest, 0o600)
			if err != nil {
				return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("stat: %w", err)}
			}
			if err := fsutil.WriteFileSync(dest, []byte(content), perm); err != nil {
				return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("write: %w", err)}
			}
			return InjectResult{Key: key, Dest: dest, Status: StatusInjected}
		}

		// Case 2: the pattern's static anchor prefix is present on a line — that
		// line is a previous injection (the placeholder was already resolved on
		// an earlier run). Replace the whole line so re-injection is idempotent
		// and value rotation replaces instead of appending a duplicate.
		if anchor := patternAnchor(pattern); anchor != "" {
			if updated, ok := replaceAnchoredLine(content, anchor, resolved); ok {
				perm, err := fsutil.WritePerm(dest, 0o600)
				if err != nil {
					return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("stat: %w", err)}
				}
				if err := fsutil.WriteFileSync(dest, []byte(updated), perm); err != nil {
					return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("write: %w", err)}
				}
				return InjectResult{Key: key, Dest: dest, Status: StatusInjected}
			}
		}
	}

	// Case 3: dest is absent, empty, or has no matching anchor — append the
	// line. Done as a whole-file durable rewrite (previous contents ride
	// along) rather than an in-place O_APPEND, so a crash or full disk can't
	// leave a torn line behind. A fresh dest — a file that will hold a
	// secret — is created 0600, not world-readable.
	//
	// A dest whose last line lacks the trailing newline gets one added first
	// (same contract as WriteSourceBlock's append): without it the injected
	// line is glued onto the user's last line ("export FOO=barexport
	// GITHUB_TOKEN=..."), the anchor then matches that glued line, and every
	// later rotation appends another glued line instead of replacing in
	// place (probed).
	line := resolved + "\n"
	content := line
	if readErr == nil && len(data) > 0 {
		content = string(data)
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += line
	}
	perm, err := fsutil.WritePerm(dest, 0o600)
	if err != nil {
		return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("stat: %w", err)}
	}
	if err := fsutil.WriteFileSync(dest, []byte(content), perm); err != nil {
		return InjectResult{Key: key, Dest: dest, Status: StatusError, Err: fmt.Errorf("write: %w", err)}
	}
	return InjectResult{Key: key, Dest: dest, Status: StatusInjected}
}

// patternAnchor returns the static prefix of pattern up to the first {{
// placeholder. If pattern has no placeholder, patternAnchor returns the whole
// pattern. The anchor identifies which line in an already-injected file belongs
// to this mapping, so a second injection replaces the stale value in place
// instead of appending a duplicate.
func patternAnchor(pattern string) string {
	if idx := strings.Index(pattern, "{{"); idx >= 0 {
		return pattern[:idx]
	}
	return pattern
}

// replaceAnchoredLine replaces the first line in content that begins with
// anchor with newLine. It returns the updated content and whether a matching
// line was found. An empty anchor never matches.
func replaceAnchoredLine(content, anchor, newLine string) (string, bool) {
	if anchor == "" {
		return content, false
	}
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		if strings.HasPrefix(ln, anchor) {
			lines[i] = newLine
			return strings.Join(lines, "\n"), true
		}
	}
	return content, false
}

func expandHome(p string) string {
	return pathutil.ExpandHome(p, currentHome())
}

// configPathFn returns the path of nestor's own config file for the
// self-inject guard. Default: the XDG location. The CLI wires the real
// live path (XDG, --config, or a local nestor.yml) through SetConfigPathFn
// on every command; nil restores the default.
var configPathFn = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "nestor", "nestor.yml")
}

// SetConfigPathFn overrides the config path the self-inject guard compares
// inject targets against. The CLI calls it once per command (root
// PersistentPreRun) so `nestor up -c /work/my.yml` guards the file it
// actually loaded, not just the XDG default: without the live path, a
// mapping whose inject target is that same file appended a rendered
// "key: value" line to the config driving the run (session #128, probed
// end-to-end). Pass nil to restore the XDG default.
func SetConfigPathFn(fn func() string) {
	if fn == nil {
		home, _ := os.UserHomeDir()
		configPathFn = func() string {
			return filepath.Join(home, ".config", "nestor", "nestor.yml")
		}
		return
	}
	configPathFn = fn
}

// currentHome returns the current user's home, or "" when the lookup fails.
// Write boundaries resolve dests through pathutil.ResolveHome so an
// unavailable home refuses tilde dests instead of writing them unexpanded.
func currentHome() string {
	home, _ := os.UserHomeDir()
	return home
}
