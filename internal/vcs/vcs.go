// Package vcs handles git-based version control for the nestor config
// directory. It delegates to the system git binary, the same pattern
// secrets uses to delegate to provider CLIs.
package vcs

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jfjrh2014/nestor/internal/fsutil"
)

// ErrGitNotFound is returned when the git binary is not on PATH.
var ErrGitNotFound = errors.New("git not found on PATH — install git to use config sync")

// HasGit reports whether the git binary is available.
func HasGit() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// IsRepo reports whether dir is inside a git working tree.
func IsRepo(dir string) bool {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	return cmd.Run() == nil
}

// Branch returns the name of the branch HEAD points at. Works on repos with
// no commits yet (unborn HEAD), where rev-parse cannot resolve. Returns ""
// (nil error) when HEAD is detached; an error when dir is not a git repo.
func Branch(dir string) (string, error) {
	if !HasGit() {
		return "", ErrGitNotFound
	}
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--quiet", "--short", "HEAD").Output()
	if err != nil {
		if !IsRepo(dir) {
			return "", fmt.Errorf("not a git repository: %s", dir)
		}
		// symbolic-ref exits 1 for a detached HEAD. Other failures, such as
		// a malformed HEAD, are not detachment: treating them as an unborn
		// branch lets EnsureUnbornAligned silently rewrite the user's HEAD.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", fmt.Errorf("reading current branch: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// unborn reports whether HEAD names a branch that has no commits yet.
func unborn(dir string) bool {
	return exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "HEAD").Run() != nil
}

// IsUnborn reports whether HEAD names a branch that has no commits yet —
// the state of a freshly-initialized repo before its first commit. A
// directory that is not a git repository reports false: rev-parse fails
// there too (probed: exit 128, "fatal: not a git repository"), and taking
// that failure as "unborn" made IsUnborn report true for every plain
// directory.
func IsUnborn(dir string) bool {
	return IsRepo(dir) && unborn(dir)
}

// mergeInProgress reports whether dir has an unfinished merge (MERGE_HEAD
// resolves). A failed pull can leave this state behind together with
// conflict markers in the worktree files.
func mergeInProgress(dir string) bool {
	return exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "MERGE_HEAD").Run() == nil
}

// advertisedSymref parses `git ls-remote --symref <remote> HEAD` output.
// It returns the advertised default branch name and whether that symref is
// unborn: real servers follow the symref line with an all-zero object id
// when HEAD names the not-yet-set default of a still-empty repo (probed —
// path-local transports advertise nothing when HEAD dangles, so the
// zero-oid shape only arrives from a hosted remote). A missing symref
// line reports ("", false).
func advertisedSymref(out string) (string, bool) {
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "ref:" && strings.HasPrefix(fields[1], "refs/heads/") {
			unborn := false
			if i+1 < len(lines) {
				oid := strings.Fields(lines[i+1])
				if len(oid) >= 1 && strings.Trim(oid[0], "0") == "" {
					unborn = true
				}
			}
			return strings.TrimPrefix(fields[1], "refs/heads/"), unborn
		}
	}
	return "", false
}

// RemoteDefaultBranch returns the branch remote pulls should read from and
// unborn pushes should adopt: the remote's advertised HEAD branch when it
// resolves; else the remote's only branch — a dangling HEAD over exactly
// one real branch is unambiguous, and is the shape of a repo whose default
// was never moved off main after a client pushed differently-named work,
// and of fresh local bare clones; else, on a still-empty hosted remote
// (zero real branches), the unborn advertisement itself — the only name
// the remote offers, and the master-vs-main default the first push should
// adopt. Returns "" when the remote is unreachable or genuinely ambiguous
// (a dangling advertisement over multiple real branches, or no
// advertisement over zero branches).
func RemoteDefaultBranch(dir, remote string) string {
	out, err := exec.Command("git", "-C", dir, "ls-remote", "--symref", remote, "HEAD").Output()
	advertised, unborn := "", false
	if err == nil {
		advertised, unborn = advertisedSymref(string(out))
	}
	if advertised != "" && !unborn {
		return advertised
	}
	heads, err := exec.Command("git", "-C", dir, "ls-remote", "--heads", remote).Output()
	if err != nil {
		return ""
	}
	var names []string
	for _, line := range strings.Split(string(heads), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.HasPrefix(fields[1], "refs/heads/") {
			names = append(names, strings.TrimPrefix(fields[1], "refs/heads/"))
		}
	}
	return defaultBranchDecision(advertised, unborn, names)
}

// defaultBranchDecision resolves the remote's default branch from the
// advertised HEAD symref and the remote's real branch list. A resolved
// advertisement wins outright. An unborn advertisement (zero-oid — probed:
// only hosted transports produce it) is the only name a still-empty remote
// offers, so it wins when no real branches exist; over any real branch it
// is the ambiguous dangling-default shape and the sole-branch fallback
// decides instead.
func defaultBranchDecision(advertised string, advertisedUnborn bool, names []string) string {
	if advertised != "" && !advertisedUnborn {
		return advertised
	}
	switch len(names) {
	case 0:
		if advertised != "" && advertisedUnborn {
			return advertised
		}
		return ""
	case 1:
		return names[0]
	default:
		return ""
	}
}

// alignUnbornWithRemote points an unborn local branch at the remote's
// default branch name before the first pull or push. Both machines must
// work on the same branch: git inits default to different names (master
// locally vs main on GitHub), and a bare HEAD refspec then splits the sync
// across two branches — pulls fail while pushes silently fork the history.
// Repos with commits are left untouched: their branch is the user's choice.
func alignUnbornWithRemote(dir, localBranch, remote string) error {
	if !unborn(dir) {
		return nil
	}
	remoteBranch := RemoteDefaultBranch(dir, remote)
	if remoteBranch == "" || remoteBranch == localBranch {
		return nil
	}
	return pointHeadAt(dir, remoteBranch)
}

// pointHeadAt points an unborn repo's HEAD at refs/heads/<branch> without
// touching any ref value: HEAD is unborn, so re-pointing it moves nothing.
func pointHeadAt(dir, branch string) error {
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "HEAD", "refs/heads/"+branch).CombinedOutput()
	if err != nil {
		return fmt.Errorf("aligning with remote branch %q: %w (%s)", branch, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Init creates a git repo in dir if one does not yet exist.
// It also writes a .gitignore that excludes local-only artifacts.
func Init(dir string) error {
	if !HasGit() {
		return ErrGitNotFound
	}
	if IsRepo(dir) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating repo dir: %w", err)
	}
	if out, err := exec.Command("git", "init", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("git init: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return WriteGitignore(dir)
}

// WriteGitignore creates a .gitignore in dir that excludes files that are
// local-only and should not be shared across machines.
func WriteGitignore(dir string) error {
	gitignore := `# nestor local-only files
snapshots/
*.local.yml
*.local.yaml
secrets.env
*.key
*.pem
`
	path := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(path); err == nil {
		return nil // already exists, don't overwrite
	}
	return fsutil.WriteFileSync(path, []byte(gitignore), 0o644)
}

// RemoteSet reports whether a remote with the given name exists.
func RemoteSet(dir, name string) bool {
	cmd := exec.Command("git", "-C", dir, "remote", "get-url", name)
	return cmd.Run() == nil
}

// SetRemote sets (or replaces) the URL for a named remote.
func SetRemote(dir, name, url string) error {
	if !HasGit() {
		return ErrGitNotFound
	}
	if RemoteSet(dir, name) {
		out, err := exec.Command("git", "-C", dir, "remote", "set-url", name, url).CombinedOutput()
		if err != nil {
			return fmt.Errorf("git remote set-url: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	out, err := exec.Command("git", "-C", dir, "remote", "add", name, url).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git remote add: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// GetRemote returns the URL for a named remote, or "" if not set.
func GetRemote(dir, name string) string {
	out, err := exec.Command("git", "-C", dir, "remote", "get-url", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Status returns the count of staged, modified, and untracked paths.
// Returns (staged, modified, untracked, error).
func Status(dir string) (staged, modified, untracked int, err error) {
	if !HasGit() {
		return 0, 0, 0, ErrGitNotFound
	}
	// porcelain v1: first two chars are XY status codes.
	// X = staged, Y = worktree.
	out, runErr := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	if runErr != nil {
		return 0, 0, 0, fmt.Errorf("git status: %w", runErr)
	}
	// NOTE: do NOT strings.TrimSpace the whole output. Porcelain's first
	// column is a space for "modified-not-staged" entries; trimming the whole
	// string strips that leading space and flips modified entries into staged.
	// Split on newlines first, then trim each line's trailing \r only.
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 1 {
			continue
		}
		x := byte(' ')
		y := byte(' ')
		if len(line) >= 1 {
			x = line[0]
		}
		if len(line) >= 2 {
			y = line[1]
		}
		// Untracked: "??"
		if x == '?' && y == '?' {
			untracked++
			continue
		}
		// Modified in worktree (not staged): " M"
		if x == ' ' && (y == 'M' || y == 'D') {
			modified++
			continue
		}
		// Anything with a non-space X is staged
		if x != ' ' && x != '?' {
			staged++
		}
	}
	return staged, modified, untracked, nil
}

// HasChanges reports whether there are staged, modified, or untracked files.
func HasChanges(dir string) (bool, error) {
	s, m, u, err := Status(dir)
	if err != nil {
		return false, err
	}
	return s+m+u > 0, nil
}

// Commit stages all changes and creates a commit with the given message.
// If the tree is clean, Commit is a no-op and returns nil.
func Commit(dir, message string) error {
	if !HasGit() {
		return ErrGitNotFound
	}
	// Stage everything
	if out, err := exec.Command("git", "-C", dir, "add", "-A").CombinedOutput(); err != nil {
		return fmt.Errorf("git add: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	// Check if there's anything to commit after staging
	has, err := HasChanges(dir)
	if err != nil {
		return err
	}
	if !has {
		return nil // clean tree, nothing to commit
	}
	// Use GIT_*_NAME/EMAIL env vars so it works even without user.name/email
	// set in local/global git config.
	cmd := exec.Command("git", "-C", dir, "commit", "-m", message)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=nestor",
		"GIT_AUTHOR_EMAIL=nestor@local",
		"GIT_COMMITTER_NAME=nestor",
		"GIT_COMMITTER_EMAIL=nestor@local",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git commit: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// EnsureUnbornAligned points an unborn local branch at the remote's
// default branch name before the first commit/push/pull. Both machines must
// work on the same branch: git inits default to different names (master
// locally vs main on GitHub), and a bare HEAD refspec then splits the sync
// across two branches — pulls fail while pushes silently fork the history.
// Repos with commits are left untouched: their branch is the user's choice.
// Call this after the remote is configured but before committing or
// syncing; by the time a first commit exists, the branch name is already
// baked in.
func EnsureUnbornAligned(dir, remote string) error {
	branch, err := Branch(dir)
	if err != nil {
		return err
	}
	return alignUnbornWithRemote(dir, branch, remote)
}

// resolveBranch returns the branch push/pull should act on, aligning an
// unborn local branch with the remote's default branch name first.
func resolveBranch(dir, remote string) (string, error) {
	if err := EnsureUnbornAligned(dir, remote); err != nil {
		return "", err
	}
	branch, err := Branch(dir)
	if err != nil {
		return "", err
	}
	if branch == "" {
		return "", fmt.Errorf("HEAD is detached — checkout a branch before syncing config")
	}
	return branch, nil
}

// Push pushes the current branch to the named remote and sets upstream.
// Before the first push, an unborn local branch adopts the remote's default
// branch name so both ends of the sync work on the same branch.
func Push(dir, remote string) error {
	if !HasGit() {
		return ErrGitNotFound
	}
	branch, err := resolveBranch(dir, remote)
	if err != nil {
		return err
	}
	cmd := exec.Command("git", "-C", dir, "push", "-u", remote, branch)
	// Connect stdin to allow credential prompts if needed
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// Pull fetches and merges the current branch from the named remote. Before
// the first pull, an unborn local branch adopts the remote's default branch
// name so the fetched history lands on the branch both machines use, and
// gets an empty baseline commit so the merge has a common ancestor. The
// merge allows unrelated histories: nestor owns both ends of the config
// repo, so a machine's first pull is unrelated by definition, never a
// user mistake worth blocking on.
//
// A pull that stops on merge conflicts aborts the merge before the error
// returns: git writes conflict markers into the tracked files it touched,
// and leaving them in place corrupts the user's config with <<<<<<< lines
// while MERGE_HEAD still marks the repo as mid-merge. The abort restores
// the pre-pull state exactly (nestor owns the merge it started), and the
// error tells the user what conflicted. A merge that was already in
// progress before the pull started is left untouched — that one is the
// user's.
func Pull(dir, remote string) error {
	if !HasGit() {
		return ErrGitNotFound
	}
	branch, err := resolveBranch(dir, remote)
	if err != nil {
		return err
	}
	if unborn(dir) {
		if err := Commit(dir, "nestor: baseline before first pull"); err != nil {
			return fmt.Errorf("baseline commit before first pull: %w", err)
		}
	}
	// A merge already in progress before the pull belongs to the user —
	// never abort it, whatever the pull does.
	userMerge := mergeInProgress(dir)
	// The merge may need a commit (first pull, divergent edits); give it the
	// same identity fallback Commit uses so virgin machines don't die on
	// "please tell me who you are".
	cmd := exec.Command("git", "-C", dir, "pull", "--allow-unrelated-histories", "--no-rebase", remote, branch)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=nestor",
		"GIT_AUTHOR_EMAIL=nestor@local",
		"GIT_COMMITTER_NAME=nestor",
		"GIT_COMMITTER_EMAIL=nestor@local",
	)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if userMerge || !mergeInProgress(dir) {
			return err
		}
		if abortErr := abortMerge(dir); abortErr != nil {
			return fmt.Errorf("pull: %w (merge abort also failed: %v — conflict markers may remain, run 'git merge --abort' manually)", err, abortErr)
		}
		return fmt.Errorf("pull: %w — merge conflicts stopped the pull; the merge was aborted and your files are back to their pre-pull state. Resolve the differences by hand or push your version first ('nestor push')", err)
	}
	return nil
}

// abortMerge aborts an in-progress merge, restoring the worktree to its
// pre-merge state.
func abortMerge(dir string) error {
	out, err := exec.Command("git", "-C", dir, "merge", "--abort").CombinedOutput()
	if err != nil {
		return fmt.Errorf("git merge --abort: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// DanglingRemoteHEAD reports whether the remote's HEAD is dangling: it
// names a branch that has no refs on the remote, or — the only shape
// path-local transports expose — advertises nothing at all while real
// branches exist. A first push to a freshly-initialized bare remote
// creates its own branch name and leaves HEAD dangling when the two
// defaults differ (GitHub-style: HEAD at main, local default master);
// from then on every git-native clone of the remote warns and checks out
// an empty worktree. The advertised name is returned when the transport
// resolves the symref (hosted remotes); path-local remotes leave it
// empty. Unreachable remotes, absent symrefs, and zero-branch (still
// empty) remotes report (false, "") — nothing to clone yet, nothing to
// heal. Once a push has landed on at least one branch, a dangling HEAD
// is the actionable kind.
func DanglingRemoteHEAD(dir, remote string) (bool, string) {
	out, err := exec.Command("git", "-C", dir, "ls-remote", "--symref", remote, "HEAD").Output()
	if err != nil {
		return false, ""
	}
	advertised, _ := advertisedSymref(string(out))
	heads, err := exec.Command("git", "-C", dir, "ls-remote", "--heads", remote).Output()
	if err != nil {
		return false, advertised
	}
	var names []string
	for _, line := range strings.Split(string(heads), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.HasPrefix(fields[1], "refs/heads/") {
			names = append(names, strings.TrimPrefix(fields[1], "refs/heads/"))
		}
	}
	return headVerdict(advertised, names)
}

// headVerdict classifies a remote HEAD state: dangling reports whether HEAD
// names a branch that has no refs on the remote, and advertised echoes the
// symref the transport resolved ("" when it did not). A zero-branch remote is
// never dangling — nothing to clone yet, nothing to heal — even when the
// transport advertises the unborn HEAD symref. A dangling advertised HEAD
// over real branches is the actionable kind: the remote's default branch was
// renamed (or its first push created a different name) and every fresh clone
// will check out nothing until HEAD is re-pointed.
func headVerdict(advertised string, names []string) (bool, string) {
	if advertised == "" {
		return len(names) >= 1, ""
	}
	if len(names) == 0 {
		return false, advertised
	}
	for _, n := range names {
		if n == advertised {
			return false, advertised // advertised branch exists: healthy
		}
	}
	return true, advertised
}

// HealRemoteHEAD repairs a dangling remote HEAD by pointing it at the
// remote's default branch — the only unambiguous choice for the
// single-branch remotes this bug produces. Repair is possible only when
// the remote is a bare repo on this machine (path-style URL); scheme or
// scp-style URLs cannot be repaired from here, and the advisory return
// says so (on hosted remotes the default branch is a settings change).
// Returns ("", nil) when the remote is healthy, empty, or was healed; a
// non-empty advisory when it needs a repair nestor cannot perform; an
// error when a directly-reachable remote failed to repair. Callers should
// warn on either non-empty result, not fail the push that just succeeded.
func HealRemoteHEAD(dir, remote string) (string, error) {
	dangling, advertised := DanglingRemoteHEAD(dir, remote)
	if !dangling {
		return "", nil
	}
	if !isLocalRemotePath(GetRemote(dir, remote)) {
		if advertised != "" {
			return fmt.Sprintf("remote advertises HEAD at %s, which does not exist — set the remote's default branch (host settings); fresh clones will check out nothing until then", advertised), nil
		}
		return "remote HEAD is dangling (names a branch that does not exist) — set the remote's default branch; fresh clones will check out nothing until then", nil
	}
	branch := RemoteDefaultBranch(dir, remote)
	if branch == "" {
		return "remote HEAD is dangling and no single branch stands out — set the remote's default branch", nil
	}
	refOut, refErr := exec.Command("git", "-C", GetRemote(dir, remote), "symbolic-ref", "HEAD", "refs/heads/"+branch).CombinedOutput()
	if refErr != nil {
		return "", fmt.Errorf("pointing HEAD at %s: %w (%s)", branch, refErr, strings.TrimSpace(string(refOut)))
	}
	return "", nil
}

// isLocalRemotePath reports whether a remote URL names a path on this
// machine (a bare repo nestor can reach directly with git -C). It ports
// git's own classification (connect.c url_is_local_not_ssh): a URL is
// local only when it has no scheme ("proto://") and no colon before the
// first slash. A colon before any slash is the scp-like syntax —
// [user@]host:path — which git dials over SSH even without the user part:
// example.com:foo/bar.git, foo:bar, and bracketed IPv6 [::1]:2222/x.git
// are all remote, not local. Windows drive letters (C:/x, c:\x) are local
// despite the colon.
func isLocalRemotePath(url string) bool {
	if url == "" || strings.Contains(url, "://") {
		return false
	}
	colon := strings.IndexByte(url, ':')
	if colon < 0 {
		return true
	}
	slash := strings.IndexAny(url, "/\\")
	if slash >= 0 && colon > slash {
		return true // a slash precedes the colon: an ordinary local path
	}
	// Colon first: scp-like host:path, unless it is a drive letter.
	return colon == 1 && ((url[0] >= 'A' && url[0] <= 'Z') || (url[0] >= 'a' && url[0] <= 'z'))
}
