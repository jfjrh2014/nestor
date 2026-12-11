// Package dotfiles deploys dotfiles from a source directory to destinations
// using either a copy or symlink strategy with optional Go template rendering.
package dotfiles

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/jfjrh2014/nestor/internal/fsutil"
	"github.com/jfjrh2014/nestor/internal/pathutil"
)

// Strategy controls how a file is deployed.
type Strategy string

const (
	// StrategyCopy copies the rendered file to dest.
	StrategyCopy Strategy = "copy"
	// StrategySymlink creates a symlink from dest to src.
	StrategySymlink Strategy = "symlink"
)

// Template maps a source template to a destination.
type Template struct {
	Src  string
	Dest string
}

// Result reports the outcome for one template deployment.
type Result struct {
	Template Template
	Status   Status
	Err      error
}

// Status of a deployment.
type Status int

const (
	StatusDeployed Status = iota
	StatusSkipped
	StatusError
)

func (s Status) String() string {
	switch s {
	case StatusDeployed:
		return "deployed"
	case StatusSkipped:
		return "skipped"
	case StatusError:
		return "error"
	}
	return "unknown"
}

// Deployer renders and deploys a single template.
//
// Funcs exposes the template functions available inside templates (e.g. env).
type Deployer struct {
	Strategy Strategy
	Source   string // root dir that template Src paths resolve from
	// PrivateDirs are directories whose desired mode is 0700, as decoded from
	// chezmoi private_ directory attributes. They are secured before deploying
	// files beneath them, including when the directory already exists.
	PrivateDirs []string
	// ProtectedDests are absolute paths the deploy must never write:
	// declared secret inject targets and nestor's own config file. Config
	// validation refuses those collisions, but a config written by hand or
	// by an older nestor that never validated reaches the engine unrefused —
	// a template over an inject target destroys the injected value on every
	// run, one over nestor.yml rewrites the config that drives it. Empty
	// (the default from status commands) disables the guard.
	ProtectedDests []string
}

// DeployAll deploys every template and returns a result per template.
// Template rendering is only applied when the src has a .tmpl extension;
// other files are copied/linked verbatim.
func (d Deployer) DeployAll(temps []Template) []Result {
	out := make([]Result, 0, len(temps))
	for _, t := range temps {
		out = append(out, d.Deploy(t))
	}
	return out
}

// Deploy renders the template at t.Src and writes it to t.Dest.
func (d Deployer) Deploy(t Template) Result {
	src := absPath(d.Source, t.Src)
	dest, destErr := pathutil.ResolveHome(t.Dest, currentHome())
	if destErr != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("dest: %w", destErr)}
	}

	// Never deploy onto a protected dest: an inject target loses its
	// injected value on every run (templates render with no secret data),
	// nestor.yml gets rewritten by the config that drives it. The engine
	// guard mirrors injectOne's self-inject guard — it covers configs
	// written by hand or by an older nestor that never validated.
	for _, protected := range d.ProtectedDests {
		if pathutil.CanonicalDest(dest, currentHome()) == pathutil.CanonicalDest(protected, currentHome()) {
			return Result{Template: t, Status: StatusError, Err: fmt.Errorf("dest %q is a protected destination (secret inject target or nestor's own config); refusing to deploy over it", t.Dest)}
		}
	}

	if _, err := os.Stat(src); err != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("src: %w", err)}
	}
	if err := d.securePrivateDirsFor(dest); err != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("private directory: %w", err)}
	}

	switch d.Strategy {
	case StrategySymlink:
		return d.symlink(src, dest, t)
	default:
		return d.copy(src, dest, t)
	}
}

func (d Deployer) securePrivateDirsFor(dest string) error {
	home := currentHome()
	for _, raw := range d.PrivateDirs {
		dir, err := pathutil.ResolveHome(raw, home)
		if err != nil {
			return fmt.Errorf("resolving %q: %w", raw, err)
		}
		rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(dest))
		if err != nil {
			return fmt.Errorf("comparing %q with %q: %w", dir, dest, err)
		}
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if err := securePrivateDirectory(dir); err != nil {
			return fmt.Errorf("%q: %w", raw, err)
		}
	}
	return nil
}

// EnsurePrivateDirectories creates/tightens every configured private dir. It
// is also used by `up` when the import contains a private directory but no
// files inside it.
func (d Deployer) EnsurePrivateDirectories() []error {
	var errs []error
	for _, raw := range d.PrivateDirs {
		dir, err := pathutil.ResolveHome(raw, currentHome())
		if err == nil {
			err = securePrivateDirectory(dir)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("private dir %q: %w", raw, err))
		}
	}
	return errs
}

func securePrivateDirectory(dir string) error {
	if dir == "" {
		return fmt.Errorf("path is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("path is a symlink; refusing to change its target permissions")
	}
	if !info.IsDir() {
		return fmt.Errorf("path is not a directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("chmod 0700: %w", err)
	}
	return nil
}

func (d Deployer) copy(src, dest string, t Template) Result {
	// Never write through a pre-existing symlink at dest: WriteFile follows
	// links, so a chezmoi/stow deployment, an old symlink-strategy leftover,
	// or a hand-made link would have its TARGET silently overwritten — and a
	// dangling link would create a brand-new file wherever it points. Refuse
	// instead; removing or replacing the link is the user's call.
	if info, err := os.Lstat(dest); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("dest %q is a symlink; remove it or switch strategy to symlink before deploying", t.Dest)}
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("mkdir: %w", err)}
	}

	// Render template if extension is .tmpl, otherwise plain copy.
	var (
		data []byte
		err  error
	)
	if strings.HasSuffix(src, ".tmpl") {
		data, err = renderTemplate(src)
	} else {
		data, err = os.ReadFile(src)
	}
	if err != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("read: %w", err)}
	}

	// Mode flows from src: a 0600 ssh key deployed at 0644 is a real leak.
	// Perm applies only at creation, so a re-deploy keeps the dest's own
	// chmod — same philosophy as skip-hand-edits: we don't stomp local state.
	perm := os.FileMode(0o644)
	if info, err := os.Stat(src); err == nil {
		perm = info.Mode().Perm()
	}

	// Durable write: temp+fsync+rename (a crash mid-write used to leave half
	// a dotfile; the dest now holds either the old or the new contents). On a
	// redeploy the dest keeps its own chmod — perm still applies at creation
	// only, WritePerm hands back the existing mode for WriteFileSync to apply.
	writePerm, err := fsutil.WritePerm(dest, perm)
	if err != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("write: %w", err)}
	}
	if err := fsutil.WriteFileSync(dest, data, writePerm); err != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("write: %w", err)}
	}

	return Result{Template: t, Status: StatusDeployed}
}

// symlinkFn is replaceable in tests so the filesystem fallback is exercised
// without relying on host-specific permission or symlink restrictions.
var symlinkFn = os.Symlink

func (d Deployer) symlink(src, dest string, t Template) Result {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("mkdir: %w", err)}
	}

	// Templates must be rendered before linking: a symlink pointed at the raw
	// .tmpl file deploys unrendered {{...}} syntax into the dotfile, bypassing
	// missingkey=error and every template feature (the copy path renders
	// first, so it never had this bug). The rendered bytes live in a stable
	// .nestor-rendered/ file beside the source — refreshed on every deploy —
	// because a temp file deleted at Deploy's return would leave the dest a
	// dangling link. Plain files link to src directly, as before.
	linkTarget := src
	if strings.HasSuffix(src, ".tmpl") {
		data, err := renderTemplate(src)
		if err != nil {
			return Result{Template: t, Status: StatusError, Err: fmt.Errorf("render: %w", err)}
		}
		renderPath := renderedLinkPath(src)
		if err := os.MkdirAll(filepath.Dir(renderPath), 0o700); err != nil {
			return Result{Template: t, Status: StatusError, Err: fmt.Errorf("render: %w", err)}
		}
		if err := fsutil.WriteFileSync(renderPath, data, 0o600); err != nil {
			return Result{Template: t, Status: StatusError, Err: fmt.Errorf("render: %w", err)}
		}
		linkTarget = renderPath
	}

	fallback := func(linkErr error) Result {
		if fallbackErr := fallbackCopy(linkTarget, dest); fallbackErr != nil {
			return Result{Template: t, Status: StatusError, Err: fmt.Errorf("symlink: %w (fallback: %v)", linkErr, fallbackErr)}
		}
		return Result{Template: t, Status: StatusDeployed}
	}

	// Reserve a unique sibling name. The former fixed dest+suffix path was
	// removed before linking; if that path belonged to the user, a successful
	// deploy silently deleted their file. The placeholder is ours, so it is
	// safe to remove before creating the temporary symlink.
	placeholder, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".nestor-tmp-link-*")
	if err != nil {
		return fallback(err)
	}
	tmpLink := placeholder.Name()
	if err := placeholder.Close(); err != nil {
		cleanupErr := os.Remove(tmpLink)
		if cleanupErr != nil && !os.IsNotExist(cleanupErr) {
			err = fmt.Errorf("%w (cleanup: %v)", err, cleanupErr)
		}
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("close symlink placeholder: %w", err)}
	}
	if err := os.Remove(tmpLink); err != nil {
		return fallback(fmt.Errorf("remove placeholder: %w", err))
	}
	if err := symlinkFn(linkTarget, tmpLink); err != nil {
		return fallback(err)
	}

	// Swap the link in without destroying the old dest first. If rename fails,
	// the old dest is still in place and only our unique temporary link is
	// removed.
	if err := os.Rename(tmpLink, dest); err != nil {
		cleanupErr := os.Remove(tmpLink)
		if cleanupErr != nil && !os.IsNotExist(cleanupErr) {
			err = fmt.Errorf("%w (cleanup temp link: %v)", err, cleanupErr)
		}
		return Result{Template: t, Status: StatusError, Err: fmt.Errorf("rename %q over %q: %w", tmpLink, dest, err)}
	}

	return Result{Template: t, Status: StatusDeployed}
}

// renderTemplate parses the file as a text/template and runs it with the
// built-in function map (env, home). Variables are not provided by the caller
// yet; Phase 2 will inject secret values.
//
// missingkey=error makes an undefined key fail the render instead of silently
// emitting "<no value>" into the deployed dotfile. It does not affect func
// calls like env or literals, only map/index lookups on missing entries.
// newTemplate is the deploy renderer's template: the funcs and options every
// .tmpl src is rendered with. RendersToItself parses with the same one so its
// answer matches what 'up' would do.
func newTemplate(name string) *template.Template {
	return template.New(name).
		Funcs(template.FuncMap{
			"env":  os.Getenv,
			"home": currentHome,
		}).
		Option("missingkey=error")
}

// RendersToItself reports whether data, rendered as a .tmpl src, comes out
// byte for byte unchanged. A captured file that does (no template actions)
// is safe to record as <name>.tmpl. One that does not, like a .bashrc alias
// with docker's --format '{{.Names}}' or vim's {{{ fold markers, would fail
// or change on every deploy, so it must be recorded as a plain copy.
func RendersToItself(data []byte) bool {
	tmpl, err := newTemplate("capture").Parse(string(data))
	if err != nil {
		return false
	}
	var buf strings.Builder
	if err := tmpl.Execute(&buf, nil); err != nil {
		return false
	}
	return buf.String() == string(data)
}

func renderTemplate(path string) ([]byte, error) {
	tmpl, err := newTemplate(filepath.Base(path)).ParseFiles(path)
	if err != nil {
		return nil, err
	}

	var buf strings.Builder
	if err := tmpl.Execute(&buf, nil); err != nil {
		return nil, err
	}

	return []byte(buf.String()), nil
}

// Render is the exported version of renderTemplate, used by 'nestor edit'
// to preview resolved template output without deploying.
func Render(path string) ([]byte, error) {
	return renderTemplate(path)
}

// fallbackCopy writes src's content to dest durably (temp + fsync + rename)
// with src's permission bits. It runs while dest is still intact, so a failed
// copy leaves the user's existing file untouched.
func fallbackCopy(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	perm := os.FileMode(0o644)
	if info, err := os.Stat(src); err == nil {
		perm = info.Mode().Perm()
	}
	return fsutil.WriteFileSync(dest, data, perm)
}

// Check compares the rendered template source against the deployed dest
// without writing anything. Used by 'nestor diff' for drift detection.
func (d Deployer) Check(src, dest string) CheckStatus {
	destPath, destErr := pathutil.ResolveHome(dest, currentHome())
	if destErr != nil {
		return CheckUnknown
	}
	srcPath := absPath(d.Source, src)

	if _, err := os.Stat(srcPath); err != nil {
		return CheckSrcMissing
	}

	stat, err := os.Lstat(destPath)
	if err != nil {
		return CheckAbsent
	}
	if stat.Mode()&os.ModeSymlink != 0 {
		// Copy strategy never manages a symlink dest: Deploy refuses to write
		// through links (see Deployer.copy — the link's TARGET would be
		// silently overwritten). Reporting "drifted" here would send the user
		// to an 'up' that fails with a different error, so the blocked state
		// gets its own verdict instead. Only symlink strategy reads the link
		// target below.
		if d.Strategy != StrategySymlink {
			return CheckForeignLink
		}
		// For symlinks, check if target points to src — either directly
		// (plain files) or at the deployed render of src (the .tmpl symlink
		// strategy links a temp file holding rendered output, see
		// Deployer.symlink).
		target, err := os.Readlink(destPath)
		if err != nil || !isRenderedLink(target, srcPath) {
			return CheckDrifted
		}
		return CheckPresent
	}

	// For copies, compare content
	var srcData []byte
	if strings.HasSuffix(srcPath, ".tmpl") {
		srcData, err = renderTemplate(srcPath)
	} else {
		srcData, err = os.ReadFile(srcPath)
	}
	if err != nil {
		return CheckDrifted
	}

	destData, err := os.ReadFile(destPath)
	if err != nil {
		return CheckAbsent
	}

	if string(srcData) == string(destData) {
		return CheckPresent
	}
	return CheckDrifted
}

// CheckStatus reports the drift state of a dotfile.
type CheckStatus int

const (
	CheckPresent CheckStatus = iota
	CheckDrifted
	CheckAbsent
	CheckSrcMissing
	CheckUnknown
	// CheckForeignLink: the dest is a symlink but the deploy strategy is
	// copy — a state copy can never have created and refuses to write
	// through. Distinct from CheckDrifted so drift reports don't advise an
	// 'up' that will fail with a symlink refusal instead of fixing anything.
	CheckForeignLink
)

func (s CheckStatus) String() string {
	switch s {
	case CheckPresent:
		return "present"
	case CheckDrifted:
		return "drifted"
	case CheckAbsent:
		return "absent"
	case CheckSrcMissing:
		return "src-missing"
	case CheckUnknown:
		return "unsupported-dest"
	case CheckForeignLink:
		return "foreign-link"
	}
	return "unknown"
}

// isRenderedLink reports whether a symlink target counts as "deployed from
// srcPath". Plain files link to srcPath itself. Rendered templates link the
// rendered-output file in renderedLinkMarker (see renderedLinkPath);
// recognition verifies the target sits in that dir and its content still
// matches a fresh render, so tampered or stale files read as drift.
//
// renderedLinkMarker names the directory the symlink strategy writes
// rendered template output to before linking: <srcdir>/.nestor-rendered/<src
// base>. It gives the link a stable target that survives Deploy, and lets
// Check recognize a deployed rendered link by content instead of drift.
const renderedLinkMarker = ".nestor-rendered"

// renderedLinkPath maps a template src to its rendered-output file beside it.
func renderedLinkPath(src string) string {
	return filepath.Join(filepath.Dir(src), renderedLinkMarker, filepath.Base(src))
}

// isRenderedLink reports whether a symlink target counts as "deployed from
// srcPath". Plain files link to srcPath itself. Rendered templates link the
// rendered-output file (renderedLinkPath); recognition verifies the target
// sits in the rendered dir and its content still matches a fresh render, so
// tampered or stale files read as drift.
func isRenderedLink(target, srcPath string) bool {
	if samePath(target, srcPath) {
		return true
	}
	if filepath.Base(filepath.Dir(target)) == renderedLinkMarker {
		data, err := os.ReadFile(target)
		if err != nil {
			return false
		}
		rendered, err := renderTemplate(srcPath)
		if err != nil {
			return false
		}
		return string(data) == string(rendered)
	}
	return false
}

// samePath reports whether two paths point at the same location after
// resolving ~ and relative segments. It does not resolve symlinks.
func samePath(a, b string) bool {
	// Normalize for comparison — handles relative vs absolute
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return absA == absB
}

func absPath(source, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(source, p)
}

// currentHome returns the current user's home, or "" when the lookup fails.
// Write boundaries resolve dests through pathutil.ResolveHome so an
// unavailable home refuses tilde dests instead of writing them unexpanded.
func currentHome() string {
	home, _ := os.UserHomeDir()
	return home
}
