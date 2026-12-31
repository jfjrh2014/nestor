package cmd

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jfjrh2014/nestor/internal/config"
)

func TestSecretsCheckNoSecrets(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, "version: 1\n")

	out := &bytes.Buffer{}
	code := runSecretsCheckForTest(t, cfgPath, out)

	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if !strings.Contains(out.String(), "no secrets declared") {
		t.Fatalf("expected 'no secrets declared', got: %s", out.String())
	}
}

func TestSecretsCheckEnvProvider(t *testing.T) {
	t.Setenv("NESTOR_TEST_KEY", "supersecret")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_TEST_KEY
      inject:
        ~/.nestor-test: "token={{.NESTOR_TEST_KEY}}"
`)

	out := &bytes.Buffer{}
	code := runSecretsCheckForTest(t, cfgPath, out)

	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	body := out.String()
	if !strings.Contains(body, "NESTOR_TEST_KEY reachable") {
		t.Fatalf("expected key reachable, got: %s", body)
	}
	// Regression: the per-key loop must surface a count of resolved keys.
	// Pre-fix, resolved/failedCount were incremented but never reported.
	if !strings.Contains(body, "1 secret(s) resolved") {
		t.Fatalf("expected resolved-count summary, got: %s", body)
	}
	if !strings.Contains(body, "all secrets reachable") {
		t.Fatalf("expected all reachable, got: %s", body)
	}
}

func TestSecretsCheckMissingKey(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_NONEXISTENT_KEY
      inject:
        ~/.nestor-test: "token={{.NESTOR_NONEXISTENT_KEY}}"
`)

	out := &bytes.Buffer{}
	code := runSecretsCheckForTest(t, cfgPath, out)

	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	body := out.String()
	if !strings.Contains(body, "not set") {
		t.Fatalf("expected 'not set' error, got: %s", body)
	}
	// Regression: a missing key must surface in the resolve summary, not just the diagnosis.
	if !strings.Contains(body, "0 resolved, 1 failed") {
		t.Fatalf("expected '0 resolved, 1 failed' summary, got: %s", body)
	}
	if !strings.Contains(body, "issue(s) found") {
		t.Fatalf("expected issue count, got: %s", body)
	}
}

// TestSecretsCheckMixedResolve verifies the resolve summary line reports
// correct counts when some keys resolve and others don't.
func TestSecretsCheckMixedResolve(t *testing.T) {
	t.Setenv("NESTOR_GOOD_KEY", "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_GOOD_KEY
      inject:
        ~/.nestor-a: "a={{.NESTOR_GOOD_KEY}}"
    - key: NESTOR_BAD_KEY
      inject:
        ~/.nestor-b: "b={{.NESTOR_BAD_KEY}}"
`)

	out := &bytes.Buffer{}
	code := runSecretsCheckForTest(t, cfgPath, out)

	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	body := out.String()
	// One resolved, one failed — both must appear in the new summary line.
	if !strings.Contains(body, "1 resolved, 1 failed") {
		t.Fatalf("expected '1 resolved, 1 failed', got: %s", body)
	}
	if !strings.Contains(body, "NESTOR_GOOD_KEY reachable") {
		t.Fatalf("expected good key marked reachable, got: %s", body)
	}
	if !strings.Contains(body, "NESTOR_BAD_KEY") {
		t.Fatalf("expected bad key mentioned in output, got: %s", body)
	}
}

func TestSecretsInjectCreatesFile(t *testing.T) {
	t.Setenv("NESTOR_TEST_TOKEN", "tok123")
	dir := t.TempDir()
	destFile := filepath.Join(dir, "target.conf")
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_TEST_TOKEN
      inject:
        `+destFile+`: "api_token={{.NESTOR_TEST_TOKEN}}"
`)

	out := &bytes.Buffer{}
	code := runSecretsInjectForTest(t, cfgPath, out)

	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}

	data, err := os.ReadFile(destFile)
	if err != nil {
		t.Fatalf("dest file not created: %v", err)
	}
	if !strings.Contains(string(data), "api_token=tok123") {
		t.Fatalf("unexpected file content: %s", string(data))
	}
	if !strings.Contains(out.String(), "1 secrets injected") {
		t.Fatalf("expected success message, got: %s", out.String())
	}
}

// TestSecretsCheckEmptyProviderWithMappings is the regression test for the
// "no secrets declared" guard bug. A config with secret mappings but an
// omitted (empty) provider is valid: config.validate() allows it,
// secrets.NewProvider("") returns the env default, and the provider literal
// must never be used as a proxy for "has secrets to act on". Before the fix
// the OR guard (provider=="" || len(mappings)==0) in runSecretsCheck /
// runSecretsInject / runDoctor short-circuited on provider=="" and silently
// reported "no secrets declared", hiding real mappings from the user.
func TestSecretsCheckEmptyProviderWithMappings(t *testing.T) {
	t.Setenv("NESTOR_EMPTY_PROVID_KEY", "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  mappings:
    - key: NESTOR_EMPTY_PROVID_KEY
      inject:
        `+filepath.Join(dir, "target")+`: "k={{.NESTOR_EMPTY_PROVID_KEY}}"
`)

	out := &bytes.Buffer{}
	code := runSecretsCheckForTest(t, cfgPath, out)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (output: %s)", code, out.String())
	}

	body := out.String()
	if strings.Contains(body, "no secrets declared") {
		t.Fatalf("regression: empty-provider-with-mappings reported 'no secrets declared'\n%s", body)
	}
	if !strings.Contains(body, "NESTOR_EMPTY_PROVID_KEY reachable") {
		t.Fatalf("expected the mapping key to be resolved and reported reachable\n%s", body)
	}
	if !strings.Contains(body, "provider: env") {
		t.Fatalf("expected provider to be reported as the resolved env default\n%s", body)
	}
}

// TestSecretsInjectEmptyProviderWithMappings mirrors the regression on the
// inject path: an empty provider must still produce a real injection.
func TestSecretsInjectEmptyProviderWithMappings(t *testing.T) {
	t.Setenv("NESTOR_EMPTY_PROVID_INJ", "injected-val")
	dir := t.TempDir()
	destFile := filepath.Join(dir, "out.conf")
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  mappings:
    - key: NESTOR_EMPTY_PROVID_INJ
      inject:
        `+destFile+`: "v={{.NESTOR_EMPTY_PROVID_INJ}}"
`)

	out := &bytes.Buffer{}
	code := runSecretsInjectForTest(t, cfgPath, out)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (output: %s)", code, out.String())
	}

	if strings.Contains(out.String(), "no secrets declared") {
		t.Fatalf("regression: inject reported 'no secrets declared' for a config with mappings\n%s", out.String())
	}

	data, err := os.ReadFile(destFile)
	if err != nil {
		t.Fatalf("dest file not created: %v", err)
	}
	if !strings.Contains(string(data), "v=injected-val") {
		t.Fatalf("expected injected value in file, got: %s", string(data))
	}
}

// runSecretsCheckForTest runs the check logic with output written directly to
// the provided buffer. Returns 0 on success, 1 on error.
func runSecretsCheckForTest(t *testing.T, cfgPath string, out *bytes.Buffer) int {
	t.Helper()
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	err := runSecretsCheck(context.Background(), out)
	if err != nil {
		return 1
	}
	return 0
}

// runSecretsInjectForTest runs the inject logic similarly.
func runSecretsInjectForTest(t *testing.T, cfgPath string, out *bytes.Buffer) int {
	t.Helper()
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	err := runSecretsInject(context.Background(), out)
	if err != nil {
		return 1
	}
	return 0
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// runSecretsCheckProfileForTest points configPath at cfgPath and runs
// runSecretsCheckProfileOut with the given profile. Pattern mirrors
// runDiffForTest (session #59) and runDoctorProfileOut (session #62).
func runSecretsCheckProfileForTest(t *testing.T, cfgPath, profile string) (string, error) {
	t.Helper()
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	out := &bytes.Buffer{}
	err := runSecretsCheckProfileOut(context.Background(), profile, out)
	return out.String(), err
}

func runSecretsInjectProfileForTest(t *testing.T, cfgPath, profile string) (string, error) {
	t.Helper()
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()

	out := &bytes.Buffer{}
	err := runSecretsInjectProfileOut(context.Background(), profile, out)
	return out.String(), err
}

// TestSecretsCheckProfileExtraKeys is the session #63 regression:
// 'nestor up --profile X' injects the profile's secret mappings (up.go
// Step 5), but 'nestor secrets check' only ever read the base config, so
// profile-only and profile-extra keys were invisible to the dry run.
func TestSecretsCheckProfileExtraKeys(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_BASE_KEY
      inject:
        ~/.nestor-test: "base={{.NESTOR_BASE_KEY}}"
profiles:
  work:
    secrets:
      - key: NESTOR_PROFILE_KEY
        inject:
          ~/.nestor-work-test: "work={{.NESTOR_PROFILE_KEY}}"
`)
	t.Setenv("NESTOR_BASE_KEY", "b")
	t.Setenv("NESTOR_PROFILE_KEY", "p")

	// Base run: only the base key is checked; the profile key is invisible.
	body, err := runSecretsCheckProfileForTest(t, cfgPath, "")
	if err != nil {
		t.Fatalf("base check: %v", err)
	}
	if !strings.Contains(body, "1 secret(s) resolved") {
		t.Fatalf("base run should resolve exactly 1, got: %s", body)
	}
	if strings.Contains(body, "NESTOR_PROFILE_KEY") {
		t.Fatalf("base run should not mention the profile key, got: %s", body)
	}

	// Profile run: both keys are checked.
	body, err = runSecretsCheckProfileForTest(t, cfgPath, "work")
	if err != nil {
		t.Fatalf("profile check: %v", err)
	}
	if !strings.Contains(body, "profile work: 1 extra secrets") {
		t.Fatalf("expected profile line, got: %s", body)
	}
	if !strings.Contains(body, "2 secret(s) resolved") {
		t.Fatalf("profile run should resolve 2, got: %s", body)
	}
	if !strings.Contains(body, "NESTOR_PROFILE_KEY reachable") {
		t.Fatalf("profile key should be checked, got: %s", body)
	}
}

// TestSecretsCheckProfileOnlyKeyingOnCount: base config with no secrets at
// all plus a profile that declares them — "no secrets declared" would be a
// lie for a work machine. Mirrors the #34/#35/#36 empty-provider lesson:
// map counts decide, nothing else.
func TestSecretsCheckProfileOnlySecrets(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
profiles:
  work:
    secrets:
      - key: NESTOR_PROFILE_ONLY
        inject:
          ~/.nestor-test: "v={{.NESTOR_PROFILE_ONLY}}"
`)
	t.Setenv("NESTOR_PROFILE_ONLY", "yes")

	body, err := runSecretsCheckProfileForTest(t, cfgPath, "work")
	if err != nil {
		t.Fatalf("profile check: %v", err)
	}
	if strings.Contains(body, "no secrets declared") {
		t.Fatalf("profile secrets must not be hidden, got: %s", body)
	}
	if !strings.Contains(body, "1 secret(s) resolved") {
		t.Fatalf("expected 1 resolved, got: %s", body)
	}
}

// TestSecretsInjectProfileWritesProfileTarget proves the profile layer is
// actually injected to disk, not just counted.
func TestSecretsInjectProfileWritesProfileTarget(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_INJ_BASE
      inject:
        `+dir+`/base.txt: "base={{.NESTOR_INJ_BASE}}"
profiles:
  work:
    secrets:
      - key: NESTOR_INJ_WORK
        inject:
          `+dir+`/work.txt: "work={{.NESTOR_INJ_WORK}}"
`)
	t.Setenv("NESTOR_INJ_BASE", "B")
	t.Setenv("NESTOR_INJ_WORK", "W")

	body, err := runSecretsInjectProfileForTest(t, cfgPath, "work")
	if err != nil {
		t.Fatalf("inject: %v", err)
	}
	if !strings.Contains(body, "resolving 2 secrets") {
		t.Fatalf("expected 2 secrets resolved, got: %s", body)
	}
	if !strings.Contains(body, "2 secrets injected") {
		t.Fatalf("expected 2 injected, got: %s", body)
	}
	base, baseErr := os.ReadFile(filepath.Join(dir, "base.txt"))
	work, workErr := os.ReadFile(filepath.Join(dir, "work.txt"))
	if baseErr != nil || workErr != nil {
		t.Fatalf("both targets must exist: base=%v work=%v", baseErr, workErr)
	}
	if string(base) != "base=B\n" || string(work) != "work=W\n" {
		t.Fatalf("wrong contents: base=%q work=%q", base, work)
	}
}

// TestSecretsCheckUnknownProfile: like diff (#59) and doctor (#62), an
// unknown profile is a hard error, not a silent base-only run.
func TestSecretsCheckUnknownProfile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	writeFile(t, cfgPath, "version: 1\n")

	_, err := runSecretsCheckProfileForTest(t, cfgPath, "nope")
	if err == nil || !strings.Contains(err.Error(), "unknown profile: nope") {
		t.Fatalf("expected unknown profile error, got: %v", err)
	}

	_, err = runSecretsInjectProfileForTest(t, cfgPath, "nope")
	if err == nil || !strings.Contains(err.Error(), "unknown profile: nope") {
		t.Fatalf("expected unknown profile error from inject, got: %v", err)
	}
}

// TestEffectiveSecretMappings locks the resolution table in one place.
func TestEffectiveSecretMappings(t *testing.T) {
	base := []config.Mapping{{Key: "b"}}
	prof := []config.Mapping{{Key: "p"}}

	cases := []struct {
		name      string
		cfg       *config.Config
		profile   string
		wantLen   int
		wantExtra int
		wantErr   bool
	}{
		{"no profile", &config.Config{Secrets: config.Secrets{Mappings: base}}, "", 1, 0, false},
		{"profile layers", &config.Config{
			Secrets:  config.Secrets{Mappings: base},
			Profiles: map[string]config.Profile{"work": {SecretMappings: prof}},
		}, "work", 2, 1, false},
		{"profile empty stays base", &config.Config{
			Secrets:  config.Secrets{Mappings: base},
			Profiles: map[string]config.Profile{"work": {}},
		}, "work", 1, 0, false},
		{"unknown profile", &config.Config{}, "ghost", 0, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, extra, err := effectiveSecretMappings(tc.cfg, tc.profile)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != tc.wantLen || len(extra) != tc.wantExtra {
				t.Fatalf("got %d mappings (%d extra), want %d (%d extra)", len(got), len(extra), tc.wantLen, tc.wantExtra)
			}
		})
	}
}

// TestSecretsCheckStatTildeTarget is the session #93 regression: the
// inject-targets loop statted the raw `~/...` string while inject expands
// it (injectOne -> expandHome), so an EXISTING file at ~/.foo was always
// reported "(will be created)" — the dry run contradicted what inject
// would actually do.
func TestSecretsCheckStatTildeTarget(t *testing.T) {
	t.Setenv("NESTOR_TEST_KEY", "supersecret")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")

	// One target that exists under the real HOME, one that does not.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir available")
	}
	existing := filepath.Join(home, ".nestor-check-existing")
	if err := os.WriteFile(existing, []byte("token=x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(existing) })

	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_TEST_KEY
      inject:
        ~/.nestor-check-existing: "token={{.NESTOR_TEST_KEY}}"
        ~/.nestor-check-absent: "token={{.NESTOR_TEST_KEY}}"
`)

	out := &bytes.Buffer{}
	cfgFile = cfgPath
	defer func() { cfgFile = "" }()
	if err := runSecretsCheckProfileOut(context.Background(), "", out); err != nil {
		t.Fatalf("check: %v\n%s", err, out.String())
	}
	body := out.String()
	// The existing target must NOT carry the will-be-created suffix: the
	// loop stats the expanded path, so it sees the file inject would see.
	if strings.Contains(body, ".nestor-check-existing (will be created)") {
		t.Errorf("existing ~/... target misreported as to-be-created:\n%s", body)
	}
	// ui colorizes the checkmark, so match on the path itself: present as
	// a bare line, never with the will-be-created suffix.
	if !strings.Contains(body, "~/.nestor-check-existing") {
		t.Errorf("existing ~/... target not reported as present:\n%s", body)
	}
	if !strings.Contains(body, "will be created") {
		t.Fatalf("absent target lost its will-be-created line:\n%s", body)
	}
	if strings.Count(body, "will be created") != 1 {
		t.Errorf("expected exactly one will-be-created line:\n%s", body)
	}
}

func TestSecretsCheckStatTargetErrorIsIssue(t *testing.T) {
	t.Setenv("NESTOR_STAT_ERROR_KEY", "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	blocker := filepath.Join(dir, "not-a-directory")
	writeFile(t, blocker, "blocking file")
	badTarget := filepath.Join(blocker, "secret.conf")
	missingTarget := filepath.Join(dir, "absent.conf")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_STAT_ERROR_KEY
      inject:
        `+badTarget+`: "token={{.NESTOR_STAT_ERROR_KEY}}"
        `+missingTarget+`: "token={{.NESTOR_STAT_ERROR_KEY}}"
`)

	out := &bytes.Buffer{}
	code := runSecretsCheckForTest(t, cfgPath, out)
	if code != 0 {
		t.Fatalf("expected diagnostic output without a command error, got %d: %s", code, out.String())
	}
	body := out.String()
	if !strings.Contains(body, badTarget+": cannot inspect target") {
		t.Errorf("non-NotExist stat failure was not reported as an issue:\n%s", body)
	}
	if strings.Contains(body, badTarget+" (will be created)") {
		t.Errorf("uninspectable target was misreported as absent:\n%s", body)
	}
	if !strings.Contains(body, missingTarget+" (will be created)") {
		t.Errorf("genuinely absent target lost its creation hint:\n%s", body)
	}
	if !strings.Contains(body, "issue(s) found") {
		t.Errorf("target inspection failure did not affect the diagnosis:\n%s", body)
	}
}

// TestSecretsCheckDirectoryTargetIsIssue pins dry-run parity with injection: a
// directory at the destination used to be reported ready by Lstat, but injectOne
// refuses it when ReadFile returns EISDIR. A regular destination stays ready,
// and check must not write into either target.
func TestSecretsCheckDirectoryTargetIsIssue(t *testing.T) {
	t.Setenv("NESTOR_CHECK_DIRECTORY_KEY", "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	directory := filepath.Join(dir, "target-dir")
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	regularTarget := filepath.Join(dir, "target.conf")
	before := []byte("user-data=keep\n")
	if err := os.WriteFile(regularTarget, before, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_CHECK_DIRECTORY_KEY
      inject:
        `+directory+`: "token={{.NESTOR_CHECK_DIRECTORY_KEY}}"
        `+regularTarget+`: "token={{.NESTOR_CHECK_DIRECTORY_KEY}}"
`)

	out := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, out); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, out.String())
	}
	body := out.String()
	if !strings.Contains(body, directory+": target is a directory; injection will refuse it") {
		t.Fatalf("directory target was not reported as an issue:\n%s", body)
	}
	if !strings.Contains(body, regularTarget) || strings.Contains(body, regularTarget+": target is a directory") {
		t.Fatalf("regular target should remain ready:\n%s", body)
	}
	if !strings.Contains(body, "issue(s) found") || strings.Contains(body, "all secrets reachable") {
		t.Fatalf("directory target did not prevent a ready diagnosis:\n%s", body)
	}
	got, err := os.ReadFile(regularTarget)
	if err != nil || !bytes.Equal(got, before) {
		t.Fatalf("check changed regular target: bytes=%q err=%v", got, err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("check wrote into directory target: %v", entries)
	}
}

// TestSecretsCheckUnreadableRegularTargetIsIssue pins the read-permission half
// of dry-run/writer parity. Injection refuses a regular file it cannot read;
// check must not report that target ready or alter either it or a valid control.
func TestSecretsCheckUnreadableRegularTargetIsIssue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits are required")
	}
	const key = "NESTOR_CHECK_UNREADABLE_REGULAR_KEY"
	t.Setenv(key, "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	target := filepath.Join(dir, "unreadable.conf")
	control := filepath.Join(dir, "control.conf")
	before := []byte("user-data=keep\n")
	if err := os.WriteFile(target, before, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(target, 0o600) })
	f, err := os.Open(target)
	if err == nil {
		_ = f.Close()
		t.Skip("current user can read a mode-000 file")
	}
	if !os.IsPermission(err) {
		t.Fatalf("opening mode-000 target: got %v, want permission error", err)
	}
	if err := os.WriteFile(control, before, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: `+key+`
      inject:
        `+target+`: "token={{.`+key+`}}"
        `+control+`: "token={{.`+key+`}}"
`)

	out := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, out); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, out.String())
	}
	body := out.String()
	if !strings.Contains(body, target+": cannot read target; injection will refuse it") {
		t.Fatalf("unreadable regular target was not reported as an issue:\n%s", body)
	}
	if !strings.Contains(body, control) || strings.Contains(body, control+": cannot read target") {
		t.Fatalf("readable control target should remain ready:\n%s", body)
	}
	if !strings.Contains(body, "1 issue(s) found") || strings.Contains(body, "all secrets reachable") {
		t.Fatalf("unreadable target must prevent a ready diagnosis:\n%s", body)
	}

	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, before) {
		t.Fatalf("check changed unreadable target: bytes=%q err=%v", got, err)
	}
	got, err = os.ReadFile(control)
	if err != nil || !bytes.Equal(got, before) {
		t.Fatalf("check changed control target: bytes=%q err=%v", got, err)
	}
}

// TestSecretsCheckNonRegularTargetIsIssue pins dry-run/writer parity for a
// special file: the check must not call a socket target ready when injection
// cannot safely read or replace it.
func TestSecretsCheckNonRegularTargetIsIssue(t *testing.T) {
	const key = "NESTOR_CHECK_SOCKET_KEY"
	t.Setenv(key, "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")
	target := filepath.Join(dir, "secret.sock")
	listener, err := net.Listen("unix", target)
	if err != nil {
		t.Skipf("Unix sockets unavailable: %v", err)
	}
	defer listener.Close()
	configText := strings.Join([]string{
		"version: 1",
		"secrets:",
		"  provider: env",
		"  mappings:",
		"    - key: " + key,
		"      inject:",
		"        " + target + ": \"token={{." + key + "}}\"",
	}, "\n") + "\n"
	writeFile(t, cfgPath, configText)

	checkOut := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, checkOut); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, checkOut.String())
	}
	body := checkOut.String()
	if !strings.Contains(body, target+": target is not a regular file; injection will refuse it") {
		t.Fatalf("special target was not reported as an issue:\n%s", body)
	}
	if !strings.Contains(body, "issue(s) found") || strings.Contains(body, "all secrets reachable") {
		t.Fatalf("special target did not prevent a ready diagnosis:\n%s", body)
	}

	injectOut := &bytes.Buffer{}
	if code := runSecretsInjectForTest(t, cfgPath, injectOut); code != 0 {
		t.Fatalf("inject returned command error: %d\n%s", code, injectOut.String())
	}
	if !strings.Contains(injectOut.String(), "not a regular file") || !strings.Contains(injectOut.String(), "0 injected, 1 failed") {
		t.Fatalf("inject did not refuse the same target:\n%s", injectOut.String())
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatalf("socket path disappeared: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket path was replaced: mode=%v", info.Mode())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("unexpected files created beside config and socket: %v", entries)
	}
}

// TestSecretsCheckSymlinkTargetIsIssue pins the dry-run contract: the injector
// refuses destination symlinks, so check must not report one as ready just
// because os.Stat follows it to an existing regular file.
func TestSecretsCheckSymlinkTargetIsIssue(t *testing.T) {
	t.Setenv("NESTOR_CHECK_SYMLINK_KEY", "present")
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, "nestor.yml")
	target := filepath.Join(dir, "target.conf")
	link := filepath.Join(dir, "alias.conf")
	writeFile(t, target, "user-data=keep\n")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_CHECK_SYMLINK_KEY
      inject:
        `+link+`: "token={{.NESTOR_CHECK_SYMLINK_KEY}}"
`)

	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	checkOut := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, checkOut); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, checkOut.String())
	}
	if !strings.Contains(checkOut.String(), link+": target is a symlink; injection will refuse it") {
		t.Fatalf("check must report the injector's symlink refusal as an issue:\n%s", checkOut.String())
	}
	if !strings.Contains(checkOut.String(), "issue(s) found") {
		t.Fatalf("symlink target did not affect the diagnosis:\n%s", checkOut.String())
	}
	if strings.Contains(checkOut.String(), link+" (will be created)") || strings.Contains(checkOut.String(), link+"\n") {
		t.Fatalf("refused symlink was reported as ready or absent:\n%s", checkOut.String())
	}

	injectOut := &bytes.Buffer{}
	if code := runSecretsInjectForTest(t, cfgPath, injectOut); code != 0 {
		t.Fatalf("inject returned command error: %d\n%s", code, injectOut.String())
	}
	if !strings.Contains(injectOut.String(), "is a symlink; remove it before injecting") || !strings.Contains(injectOut.String(), "0 injected, 1 failed") {
		t.Fatalf("inject should refuse the same target:\n%s", injectOut.String())
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, before) {
		t.Fatalf("target changed despite symlink refusal: before=%q after=%q", before, got)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink was replaced: mode=%v", info.Mode())
	}
	gotLink, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if gotLink != target {
		t.Fatalf("symlink target changed: got %q want %q", gotLink, target)
	}
}

// TestSecretsCheckCustomConfigSelfInjectTargetIsIssue pins dry-run parity for
// a non-XDG config path: validation only knows the XDG config location, while
// the live injector also refuses its active --config file.
func TestSecretsCheckCustomConfigSelfInjectTargetIsIssue(t *testing.T) {
	const key = "NESTOR_CHECK_LIVE_CONFIG_KEY"
	t.Setenv(key, "present")
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfgPath := filepath.Join(home, "custom.yml")
	original := "version: 1\nsecrets:\n  provider: env\n  mappings:\n    - key: " + key + "\n      inject:\n        " + cfgPath + ": \"token={{." + key + "}}\"\n"
	writeFile(t, cfgPath, original)

	out := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, out); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, out.String())
	}
	body := out.String()
	want := cfgPath + ": target is nestor's own config file; injection will refuse it"
	if !strings.Contains(body, want) {
		t.Fatalf("custom config target was not reported as an injector refusal:\n%s", body)
	}
	if !strings.Contains(body, "1 issue(s) found") || strings.Contains(body, "all secrets reachable") {
		t.Fatalf("self-inject target must prevent a ready diagnosis:\n%s", body)
	}
	if strings.Contains(body, cfgPath+" (will be created)") {
		t.Fatalf("existing config target was reported absent:\n%s", body)
	}
	if got, err := os.ReadFile(cfgPath); err != nil || string(got) != original {
		t.Fatalf("dry run changed config: bytes=%q err=%v", got, err)
	}

	// A separate ordinary target is still a valid control and stays untouched.
	control := filepath.Join(home, "target.conf")
	before := []byte("user-data=keep\n")
	if err := os.WriteFile(control, before, 0o644); err != nil {
		t.Fatal(err)
	}
	controlConfig := filepath.Join(home, "control.yml")
	writeFile(t, controlConfig, "version: 1\nsecrets:\n  provider: env\n  mappings:\n    - key: "+key+"\n      inject:\n        "+control+": \"token={{."+key+"}}\"\n")
	controlOut := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, controlConfig, controlOut); code != 0 {
		t.Fatalf("control check returned command error: %d\n%s", code, controlOut.String())
	}
	if !strings.Contains(controlOut.String(), control) || !strings.Contains(controlOut.String(), "all secrets reachable") || strings.Contains(controlOut.String(), "issue(s) found") {
		t.Fatalf("ordinary target should remain ready:\n%s", controlOut.String())
	}
	if got, err := os.ReadFile(control); err != nil || !bytes.Equal(got, before) {
		t.Fatalf("check changed control target: bytes=%q err=%v", got, err)
	}
}

// TestSecretsCheckDanglingParentSymlinkIsIssue pins dry-run parity when a
// target is below a dangling parent symlink. Lstat on the target reports
// ENOENT, but inject cannot create the parent through the unresolved link.
func TestSecretsCheckDanglingParentSymlinkIsIssue(t *testing.T) {
	const key = "NESTOR_CHECK_DANGLING_PARENT_KEY"
	t.Setenv(key, "present")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nestor.yml")

	missingDir := filepath.Join(dir, "not-created")
	brokenParent := filepath.Join(dir, "redirect")
	if err := os.Symlink(missingDir, brokenParent); err != nil {
		t.Fatal(err)
	}
	brokenTarget := filepath.Join(brokenParent, "nested", "secret.conf")

	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	validParent := filepath.Join(dir, "linked")
	if err := os.Symlink(realDir, validParent); err != nil {
		t.Fatal(err)
	}
	validTarget := filepath.Join(validParent, "control.conf")

	ordinaryTarget := filepath.Join(dir, "new", "nested", "ordinary.conf")
	writeFile(t, cfgPath, "version: 1\nsecrets:\n  provider: env\n  mappings:\n    - key: "+key+"\n      inject:\n        "+brokenTarget+": \"broken={{."+key+"}}\"\n        "+validTarget+": \"valid={{."+key+"}}\"\n        "+ordinaryTarget+": \"ordinary={{."+key+"}}\"\n")
	configBefore, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	checkOut := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, checkOut); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, checkOut.String())
	}
	body := checkOut.String()
	if !strings.Contains(body, "issue(s) found") || strings.Contains(body, "all secrets reachable") || strings.Contains(body, brokenTarget+" (will be created)") {
		t.Errorf("dangling parent symlink was reported ready:\n%s", body)
	}
	if !strings.Contains(body, validTarget+" (will be created)") {
		t.Errorf("valid directory symlink was rejected:\n%s", body)
	}
	if !strings.Contains(body, ordinaryTarget+" (will be created)") {
		t.Errorf("ordinary missing parents were rejected:\n%s", body)
	}
	if _, err := os.Lstat(filepath.Join(realDir, "control.conf")); !os.IsNotExist(err) {
		t.Errorf("check created valid-symlink target: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
		t.Errorf("check created ordinary missing parent: %v", err)
	}
	if _, err := os.Stat(missingDir); !os.IsNotExist(err) {
		t.Errorf("check created dangling symlink target: %v", err)
	}
	configAfter, err := os.ReadFile(cfgPath)
	if err != nil || !bytes.Equal(configAfter, configBefore) {
		t.Errorf("check changed config: bytes=%q err=%v", configAfter, err)
	}

	injectOut := &bytes.Buffer{}
	if code := runSecretsInjectForTest(t, cfgPath, injectOut); code != 0 {
		t.Fatalf("inject returned command error: %d\n%s", code, injectOut.String())
	}
	if !strings.Contains(injectOut.String(), "2 injected, 1 failed") {
		t.Fatalf("inject results did not distinguish blocked and creatable parents:\n%s", injectOut.String())
	}
	if _, err := os.Lstat(brokenTarget); !os.IsNotExist(err) {
		t.Errorf("inject created target through dangling symlink: %v", err)
	}
	if info, err := os.Lstat(brokenParent); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("parent symlink changed: info=%v err=%v", info, err)
	}
	if _, err := os.Stat(missingDir); !os.IsNotExist(err) {
		t.Errorf("dangling symlink target unexpectedly created: %v", err)
	}
	for _, tc := range []struct {
		path string
		want string
	}{{validTarget, "valid=present\n"}, {ordinaryTarget, "ordinary=present\n"}} {
		got, err := os.ReadFile(tc.path)
		if err != nil || string(got) != tc.want {
			t.Errorf("inject control %q = %q, %v; want %q", tc.path, got, err, tc.want)
		}
	}
}

// TestSecretsCheckHardLinkConfigAliasIsIssue pins the live-config guard by
// file identity as well as path spelling. A hard-link alias must not look like
// an ordinary ready injection target in the dry run.
func TestSecretsCheckHardLinkConfigAliasIsIssue(t *testing.T) {
	const key = "NESTOR_CHECK_HARDLINK_CONFIG_KEY"
	t.Setenv(key, "present")
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, "custom.yml")
	alias := filepath.Join(home, "config-alias.yml")
	original := "version: 1\nsecrets:\n  provider: env\n  mappings:\n    - key: " + key + "\n      inject:\n        " + alias + ": \"token={{." + key + "}}\"\n"
	writeFile(t, cfgPath, original)
	if err := os.Link(cfgPath, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	cfgInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	aliasInfo, err := os.Stat(alias)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(cfgInfo, aliasInfo) {
		t.Fatal("fixture paths are not hard links to the same file")
	}

	out := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, out); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, out.String())
	}
	body := out.String()
	want := alias + ": target is nestor's own config file; injection will refuse it"
	if !strings.Contains(body, want) || !strings.Contains(body, "1 issue(s) found") || strings.Contains(body, "all secrets reachable") {
		t.Fatalf("hard-link alias was not reported as a config-target issue:\n%s", body)
	}
	for _, name := range []string{cfgPath, alias} {
		got, err := os.ReadFile(name)
		if err != nil || string(got) != original {
			t.Fatalf("dry run changed %s: bytes=%q err=%v", name, got, err)
		}
	}
}

// TestSecretsCheckTildeTargetWithoutHomeIsIssue pins parity with injection:
// check must not inspect a literal ./~/ path when tilde expansion is impossible.
func TestSecretsCheckTildeTargetWithoutHomeIsIssue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME is not the Windows home-directory variable")
	}
	t.Setenv("HOME", "")
	t.Setenv("NESTOR_HOMELESS_CHECK_KEY", "present")
	work := t.TempDir()
	chdirScope(t, work)

	literalHome := filepath.Join(work, "~")
	if err := os.MkdirAll(literalHome, 0o755); err != nil {
		t.Fatal(err)
	}
	existingTildeTarget := "~/.homeless-existing"
	missingTildeTarget := "~/.homeless-missing"
	existingDecoy := filepath.Join(literalHome, ".homeless-existing")
	missingDecoy := filepath.Join(literalHome, ".homeless-missing")
	before := []byte("user-data=keep\n")
	if err := os.WriteFile(existingDecoy, before, 0o644); err != nil {
		t.Fatal(err)
	}
	absoluteTarget := filepath.Join(work, "absolute.conf")
	writeFile(t, absoluteTarget, "plain-path=keep\n")

	cfgPath := filepath.Join(work, "nestor.yml")
	writeFile(t, cfgPath, `version: 1
secrets:
  provider: env
  mappings:
    - key: NESTOR_HOMELESS_CHECK_KEY
      inject:
        ~/.homeless-existing: "token={{.NESTOR_HOMELESS_CHECK_KEY}}"
        ~/.homeless-missing: "token={{.NESTOR_HOMELESS_CHECK_KEY}}"
        `+absoluteTarget+`: "token={{.NESTOR_HOMELESS_CHECK_KEY}}"
`)

	out := &bytes.Buffer{}
	if code := runSecretsCheckForTest(t, cfgPath, out); code != 0 {
		t.Fatalf("check returned command error: %d\n%s", code, out.String())
	}
	body := out.String()
	for _, dest := range []string{existingTildeTarget, missingTildeTarget} {
		if !strings.Contains(body, dest+": cannot resolve target: cannot expand") {
			t.Errorf("unexpandable target %q was not reported as an issue:\n%s", dest, body)
		}
		if strings.Contains(body, dest+" (will be created)") || strings.Contains(body, dest+"\n") {
			t.Errorf("unexpandable target %q was reported as ready or absent:\n%s", dest, body)
		}
	}
	if !strings.Contains(body, absoluteTarget) {
		t.Errorf("absolute target should remain inspectable without HOME:\n%s", body)
	}
	if !strings.Contains(body, "2 issue(s) found") || strings.Contains(body, "all secrets reachable") {
		t.Errorf("unexpandable targets must prevent a ready diagnosis:\n%s", body)
	}
	if !strings.Contains(body, "NESTOR_HOMELESS_CHECK_KEY reachable") {
		t.Errorf("secret resolution should remain unaffected:\n%s", body)
	}

	if got, err := os.ReadFile(existingDecoy); err != nil || !bytes.Equal(got, before) {
		t.Errorf("check changed literal-tilde decoy: bytes=%q err=%v", got, err)
	}
	if _, err := os.Lstat(missingDecoy); !os.IsNotExist(err) {
		t.Errorf("check created a literal-tilde target: %v", err)
	}
}
