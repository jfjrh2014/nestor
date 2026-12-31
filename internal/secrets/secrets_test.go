package secrets

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mockCmdOut records every command it was asked to run and returns canned
// output. out is returned when err is nil; resp lets individual commands be
// scripted by name for cases where multiple calls happen.
type mockCmdOut struct {
	calls []outCall
	out   []byte
	err   error
}

type outCall struct {
	name string
	args []string
}

func (m *mockCmdOut) Output(name string, args ...string) ([]byte, error) {
	m.calls = append(m.calls, outCall{name, append([]string{}, args...)})
	if m.err != nil {
		return nil, m.err
	}
	return m.out, nil
}

// swapCmdOut replaces the package-level cmdOut for the duration of a test
// and returns a restore func. All provider tests must use this so they never
// shell out to real secret managers.
func swapCmdOut(c cmdOutput) func() {
	old := cmdOut
	cmdOut = c
	return func() { cmdOut = old }
}

// assertOutCall fails the test unless the mock recorded exactly one call to
// name with the expected args.
func assertOutCall(t *testing.T, m *mockCmdOut, name string, args ...string) {
	t.Helper()
	if len(m.calls) != 1 {
		t.Fatalf("expected 1 command call, got %d: %v", len(m.calls), m.calls)
	}
	if m.calls[0].name != name {
		t.Fatalf("command = %q, want %q", m.calls[0].name, name)
	}
	if len(m.calls[0].args) != len(args) {
		t.Fatalf("args = %v, want %v", m.calls[0].args, args)
	}
	for i := range args {
		if m.calls[0].args[i] != args[i] {
			t.Fatalf("args = %v, want %v", m.calls[0].args, args)
		}
	}
}

func TestEnvProvider(t *testing.T) {
	t.Setenv("NESTOR_TOKEN", "abc123")
	p := EnvProvider{}
	v, err := p.Resolve("NESTOR_TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	if v != "abc123" {
		t.Fatalf("got %q, want abc123", v)
	}
}

func TestEnvProviderMissing(t *testing.T) {
	p := EnvProvider{}
	_, err := p.Resolve("NESTOR_DEFINITELY_NOT_SET_XYZ")
	if err == nil {
		t.Fatal("expected error for missing env var")
	}
}

// --- CLI-backed providers (runner-injected, no real binaries needed) ---

func TestOnePasswordProviderResolve(t *testing.T) {
	m := &mockCmdOut{out: []byte("op-secret\n")}
	defer swapCmdOut(m)()

	p := OnePasswordProvider{}
	v, err := p.Resolve("op://vault/item/field")
	if err != nil {
		t.Fatal(err)
	}
	if v != "op-secret" {
		t.Fatalf("value = %q, want %q", v, "op-secret")
	}
	assertOutCall(t, m, "op", "read", "op://vault/item/field")
	if p.Name() != "1password" {
		t.Fatalf("Name() = %q", p.Name())
	}
}

func TestOnePasswordProviderFailure(t *testing.T) {
	m := &mockCmdOut{err: errors.New("exit status 1")}
	defer swapCmdOut(m)()

	_, err := OnePasswordProvider{}.Resolve("op://x/y/z")
	if err == nil {
		t.Fatal("expected error when op fails")
	}
	if !strings.Contains(err.Error(), "op read") {
		t.Fatalf("error should mention command and key: %v", err)
	}
}

func TestBitwardenProviderResolve(t *testing.T) {
	m := &mockCmdOut{out: []byte("  bw-secret  \n")}
	defer swapCmdOut(m)()

	p := BitwardenProvider{}
	v, err := p.Resolve("github_token")
	if err != nil {
		t.Fatal(err)
	}
	if v != "bw-secret" {
		t.Fatalf("value = %q, want trimmed %q", v, "bw-secret")
	}
	assertOutCall(t, m, "bw", "get", "password", "github_token")
	if p.Name() != "bitwarden" {
		t.Fatalf("Name() = %q", p.Name())
	}
}

func TestBitwardenProviderFailure(t *testing.T) {
	m := &mockCmdOut{err: errors.New("not found")}
	defer swapCmdOut(m)()

	_, err := BitwardenProvider{}.Resolve("nope")
	if err == nil {
		t.Fatal("expected error when bw fails")
	}
	if !strings.Contains(err.Error(), "bw get password") {
		t.Fatalf("error should mention command and key: %v", err)
	}
}

func TestVaultProviderResolvePlainPath(t *testing.T) {
	// No # in the key: field defaults to "value".
	m := &mockCmdOut{out: []byte("v-secret\n")}
	defer swapCmdOut(m)()

	p := VaultProvider{}
	v, err := p.Resolve("secret/data/app")
	if err != nil {
		t.Fatal(err)
	}
	if v != "v-secret" {
		t.Fatalf("value = %q", v)
	}
	assertOutCall(t, m, "vault", "read", "-field=value", "secret/data/app")
	if p.Name() != "vault" {
		t.Fatalf("Name() = %q", p.Name())
	}
}

func TestVaultProviderParseKey(t *testing.T) {
	tests := []struct {
		key      string
		wantPath string
		wantArg  string // full -field flag value
	}{
		{"secret/data/app", "secret/data/app", "-field=value"},
		{"secret/data/app#password", "secret/data/app", "-field=password"},
		{"kv/prod/db#conn_str", "kv/prod/db", "-field=conn_str"},
	}
	for _, tt := range tests {
		m := &mockCmdOut{out: []byte("x\n")}
		func() {
			defer swapCmdOut(m)()
			if _, err := (VaultProvider{}).Resolve(tt.key); err != nil {
				t.Fatalf("Resolve(%q): %v", tt.key, err)
			}
		}()
		assertOutCall(t, m, "vault", "read", tt.wantArg, tt.wantPath)
	}
}

func TestVaultProviderFailure(t *testing.T) {
	m := &mockCmdOut{err: errors.New("permission denied")}
	defer swapCmdOut(m)()

	_, err := VaultProvider{}.Resolve("secret/data/app#password")
	if err == nil {
		t.Fatal("expected error when vault fails")
	}
	// The wrapped error should reference the original key (incl. #field), not
	// just the split path.
	if !strings.Contains(err.Error(), "secret/data/app#password") {
		t.Fatalf("error should mention original key: %v", err)
	}
}

func TestResolveAllMultipleCommands(t *testing.T) {
	// Two mappings through the same CLI provider: both commands run.
	m := &mockCmdOut{out: []byte("val\n")}
	defer swapCmdOut(m)()

	mappings := []Mapping{
		{Key: "github_token"},
		{Key: "api_key"},
	}
	vals, err := ResolveAll(BitwardenProvider{}, mappings)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.calls) != 2 {
		t.Fatalf("expected 2 command calls, got %d", len(m.calls))
	}
	if vals["github_token"] != "val" || vals["api_key"] != "val" {
		t.Fatalf("vals = %v", vals)
	}
}

func TestInjectAllExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir available")
	}

	// Dest with a ~ prefix: injectOne must expand it to the real home dir.
	// Use a throwaway path under home so the test never touches real configs.
	dest := "~/.nestor-test-inject-home"
	real := filepath.Join(home, ".nestor-test-inject-home")
	defer os.Remove(real)

	vals := map[string]string{"token": "tok"}
	mappings := []Mapping{{
		Key:    "token",
		Inject: map[string]string{dest: "token={{.Key}}"},
	}}

	results := InjectAll(vals, mappings)
	if len(results) != 1 || results[0].Status != StatusInjected {
		t.Fatalf("expected injected, got %+v", results)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		t.Fatalf("dest not created at expanded home path: %v", err)
	}
	if !strings.Contains(string(data), "token=tok") {
		t.Fatalf("content = %q", data)
	}
}

func TestInjectAllNoResolvedValue(t *testing.T) {
	// Mapping present but its key absent from vals: must report an error
	// result, not panic or silently skip.
	dir := t.TempDir()
	dest := filepath.Join(dir, "config.yml")

	mappings := []Mapping{{
		Key:    "ghost_key",
		Inject: map[string]string{dest: "x={{.Key}}"},
	}}
	results := InjectAll(map[string]string{}, mappings)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Status != StatusError {
		t.Fatalf("expected StatusError, got %s", results[0].Status)
	}
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "no resolved value") {
		t.Fatalf("expected 'no resolved value' error, got %v", results[0].Err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("dest should not be created when value is missing")
	}
}

// TestInjectAllRefusesEmptyResolvedValueWithoutWriting pins the dry-run/writer
// contract: CLI providers can return only whitespace, which Resolve trims to
// an empty value. secrets check reports that value as an issue, so inject must
// not erase an existing value or create a blank secret file.
func TestInjectAllRefusesEmptyResolvedValueWithoutWriting(t *testing.T) {
	mock := &mockCmdOut{out: []byte("\n")}
	defer swapCmdOut(mock)()

	emptyValue, err := OnePasswordProvider{}.Resolve("op://vault/item/token")
	if err != nil {
		t.Fatalf("resolve empty provider result: %v", err)
	}
	if emptyValue != "" {
		t.Fatalf("trimmed provider value = %q, want empty", emptyValue)
	}

	for _, tc := range []struct {
		name       string
		existing   []byte
		wantExists bool
	}{
		{name: "existing target remains intact", existing: []byte("token=old\n"), wantExists: true},
		{name: "missing target is not created"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "nested", "token.conf")
			if tc.wantExists {
				if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dest, tc.existing, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			mappings := []Mapping{{
				Key:    "token",
				Inject: map[string]string{dest: "token={{.Key}}"},
			}}
			results := InjectAll(map[string]string{"token": emptyValue}, mappings)
			if len(results) != 1 || results[0].Status != StatusError {
				t.Fatalf("empty value should be refused, got %+v", results)
			}
			if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "empty") {
				t.Fatalf("expected empty-value refusal, got %v", results[0].Err)
			}

			if tc.wantExists {
				got, err := os.ReadFile(dest)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != string(tc.existing) {
					t.Fatalf("existing target changed: got %q, want %q", got, tc.existing)
				}
			} else {
				if _, err := os.Stat(dest); !os.IsNotExist(err) {
					t.Fatalf("empty target was created or inspection failed: %v", err)
				}
				if _, err := os.Stat(filepath.Dir(dest)); !os.IsNotExist(err) {
					t.Fatalf("empty target parent was created or inspection failed: %v", err)
				}
			}
		})
	}
	if len(mock.calls) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(mock.calls))
	}
}

// TestInjectAllMkdirBlocked covers the mkdir-error branch: a regular file
// sitting where a directory would need to be created makes MkdirAll fail,
// which must surface as a StatusError result rather than a panic.
func TestInjectAllMkdirBlocked(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("i am a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(blocker, "nested", "config.yml") // blocker/file/... fails

	mappings := []Mapping{{
		Key:    "token",
		Inject: map[string]string{dest: "token={{.Key}}"},
	}}
	results := InjectAll(map[string]string{"token": "tok"}, mappings)
	if len(results) != 1 || results[0].Status != StatusError {
		t.Fatalf("expected StatusError, got %+v", results)
	}
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "mkdir") {
		t.Fatalf("expected mkdir error, got %v", results[0].Err)
	}
}

// TestInjectAllDestIsDirectory covers the refusal path when dest itself is
// a directory: ReadFile fails with EISDIR, so the injection refuses up front
// ("read dest") instead of reaching the durable writer and failing at the
// rename with a cryptic "file exists" (the pre-fix behavior this test used
// to pin).
func TestInjectAllDestIsDirectory(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "iamdir")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}

	mappings := []Mapping{{
		Key:    "token",
		Inject: map[string]string{dest: "token={{.Key}}"},
	}}
	results := InjectAll(map[string]string{"token": "tok"}, mappings)
	if len(results) != 1 || results[0].Status != StatusError {
		t.Fatalf("expected StatusError, got %+v", results)
	}
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "read dest") {
		t.Fatalf("expected read-dest refusal on directory dest, got %v", results[0].Err)
	}
	// Nothing written anywhere: no temp litter in the parent, nothing in the
	// directory dest itself.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "iamdir" {
		t.Fatalf("temp litter in parent dir: %v", entries)
	}
	inner, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(inner) != 0 {
		t.Fatalf("directory dest was written into: %v", inner)
	}
}

func TestStatusString(t *testing.T) {
	if StatusInjected.String() != "injected" {
		t.Errorf("StatusInjected.String() = %q", StatusInjected.String())
	}
	if StatusError.String() != "error" {
		t.Errorf("StatusError.String() = %q", StatusError.String())
	}
	if Status(42).String() != "unknown" {
		t.Errorf("unknown status String() = %q", Status(42).String())
	}
}

// TestExpandHomeTildeAndPlain covers the home-expansion helper directly.
func TestExpandHomeTildeAndPlain(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir available")
	}
	if got := expandHome(""); got != "" {
		t.Errorf("expandHome(\"\") = %q, want empty", got)
	}
	if got := expandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("expandHome(/abs/path) = %q", got)
	}
	if got := expandHome("~/x"); got != filepath.Join(home, "x") {
		t.Errorf("expandHome(~/x) = %q, want %q", got, filepath.Join(home, "x"))
	}
	if got := expandHome("~"); got != filepath.Join(home) {
		t.Errorf("expandHome(~) = %q, want %q", got, home)
	}
}

func TestNewProvider(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"env", true},
		{"", true},
		{"1password", true},
		{"bitwarden", true},
		{"vault", true},
		{"bogus", false},
	}
	for _, tt := range tests {
		p, err := NewProvider(tt.name)
		if tt.ok && err != nil {
			t.Errorf("NewProvider(%q): unexpected error %v", tt.name, err)
		}
		if !tt.ok && err == nil {
			t.Errorf("NewProvider(%q): expected error, got %v", tt.name, p)
		}
	}
}

func TestResolveAll(t *testing.T) {
	t.Setenv("SECRET_A", "val_a")
	t.Setenv("SECRET_B", "val_b")

	mappings := []Mapping{
		{Key: "SECRET_A"},
		{Key: "SECRET_B"},
	}
	vals, err := ResolveAll(EnvProvider{}, mappings)
	if err != nil {
		t.Fatal(err)
	}
	if vals["SECRET_A"] != "val_a" {
		t.Fatalf("SECRET_A = %q", vals["SECRET_A"])
	}
	if vals["SECRET_B"] != "val_b" {
		t.Fatalf("SECRET_B = %q", vals["SECRET_B"])
	}
}

func TestResolveAllMissing(t *testing.T) {
	mappings := []Mapping{{Key: "NESTOR_NOPE"}}
	_, err := ResolveAll(EnvProvider{}, mappings)
	if err == nil {
		t.Fatal("expected error for missing secret")
	}
}

func TestInjectAllAppendNew(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "config.yml")

	vals := map[string]string{"github_token": "ghp_abc123"}
	mappings := []Mapping{{
		Key:    "github_token",
		Inject: map[string]string{dest: "oauth_token: {{.Key}}"},
	}}

	results := InjectAll(vals, mappings)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Status != StatusInjected {
		t.Fatalf("expected Injected, got %s (%v)", results[0].Status, results[0].Err)
	}

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	want := "oauth_token: ghp_abc123\n"
	if string(data) != want {
		t.Fatalf("got %q, want %q", string(data), want)
	}
}

func TestInjectAllReplaceExisting(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "config.yml")

	// Write existing content with the placeholder pattern.
	os.WriteFile(dest, []byte("oauth_token: {{.Key}}\nother: yes\n"), 0o600)

	vals := map[string]string{"github_token": "ghp_replaced"}
	mappings := []Mapping{{
		Key:    "github_token",
		Inject: map[string]string{dest: "oauth_token: {{.Key}}"},
	}}

	results := InjectAll(vals, mappings)
	if results[0].Status != StatusInjected {
		t.Fatalf("expected Injected, got %s (%v)", results[0].Status, results[0].Err)
	}

	data, _ := os.ReadFile(dest)
	content := string(data)
	if !strings.Contains(content, "oauth_token: ghp_replaced") {
		t.Fatalf("expected replacement in content, got %q", content)
	}
	if !strings.Contains(content, "other: yes") {
		t.Fatalf("expected 'other: yes' preserved, got %q", content)
	}
}

func TestInjectAllCreatesDir(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "deep", "nested", "config.yml")

	vals := map[string]string{"token": "xyz"}
	mappings := []Mapping{{
		Key:    "token",
		Inject: map[string]string{dest: "token={{.Key}}"},
	}}

	results := InjectAll(vals, mappings)
	if results[0].Status != StatusInjected {
		t.Fatalf("expected Injected, got %s (%v)", results[0].Status, results[0].Err)
	}

	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("dest not created: %v", err)
	}
}

// countLines counts the number of '\n' characters in data. A trailing newline
// after content counts as one line. Empty input is zero lines.
func countLines(data []byte) int {
	n := 0
	for _, b := range data {
		if b == '\n' {
			n++
		}
	}
	return n
}

// TestInjectAllReinjectIdempotent re-runs injection with the same value and
// asserts the dest does not grow a duplicate line. This guards against the
// regression where, after the first injection, the dest holds the resolved
// value (not the literal pattern), so the pattern-match check misses and the
// code falls through to append.
func TestInjectAllReinjectIdempotent(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "config.yml")

	mappings := []Mapping{{
		Key:    "github_token",
		Inject: map[string]string{dest: "oauth_token: {{.Key}}"},
	}}

	InjectAll(map[string]string{"github_token": "ghp_first"}, mappings)
	d1, _ := os.ReadFile(dest)
	if got := countLines(d1); got != 1 {
		t.Fatalf("after 1st inject: want 1 line, got %d (%q)", got, d1)
	}

	// Re-inject with the same value — must not append.
	InjectAll(map[string]string{"github_token": "ghp_first"}, mappings)
	d2, _ := os.ReadFile(dest)
	if got := countLines(d2); got != 1 {
		t.Fatalf("after 2nd inject: want 1 line, got %d (duplicate appended) (%q)", got, d2)
	}
}

// TestInjectAllRotatesInPlace injects a value, then re-injects with a rotated
// value. The rotated line must replace the old value, not append a new line.
func TestInjectAllRotatesInPlace(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "config.yml")

	mappings := []Mapping{{
		Key:    "github_token",
		Inject: map[string]string{dest: "oauth_token: {{.Key}}"},
	}}

	InjectAll(map[string]string{"github_token": "ghp_old"}, mappings)
	InjectAll(map[string]string{"github_token": "ghp_new"}, mappings)

	data, _ := os.ReadFile(dest)
	content := string(data)
	if strings.Contains(content, "ghp_old") {
		t.Fatalf("stale value still present after rotation: %q", content)
	}
	if !strings.Contains(content, "oauth_token: ghp_new") {
		t.Fatalf("rotated value not present: %q", content)
	}
	if got := countLines(data); got != 1 {
		t.Fatalf("expected 1 line after rotation, got %d (%q)", got, content)
	}
}

// TestInjectAllNamedPlaceholderIdempotent exercises the {{.<key>}} (named) form
// of the placeholder, which is what the nestor.yml example uses. After a first
// injection the dest holds the resolved value; a second run must replace the
// line in place, not duplicate it.
func TestInjectAllNamedPlaceholderIdempotent(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "hosts.yml")

	mappings := []Mapping{{
		Key:    "github_token",
		Inject: map[string]string{dest: "oauth_token: {{.github_token}}"},
	}}

	InjectAll(map[string]string{"github_token": "ghp_one"}, mappings)
	InjectAll(map[string]string{"github_token": "ghp_two"}, mappings)

	data, _ := os.ReadFile(dest)
	content := string(data)
	if strings.Contains(content, "ghp_one") {
		t.Fatalf("stale value present after rotation: %q", content)
	}
	if !strings.Contains(content, "oauth_token: ghp_two") {
		t.Fatalf("expected rotated value, got %q", content)
	}
	if got := countLines(data); got != 1 {
		t.Fatalf("expected 1 line after re-inject, got %d (%q)", got, content)
	}
}

// TestInjectAllPreserves neighbouringLines ensures the anchor-based line
// replacement only swaps the anchored line and leaves the rest of the file
// untouched.
func TestInjectAllPreservesNeighbouringLines(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "config.yml")

	// Start from a file that already has unrelated content around the anchor.
	startup := "user: marcus\noauth_token: {{.Key}}\neditor: nvim\n"
	if err := os.WriteFile(dest, []byte(startup), 0o600); err != nil {
		t.Fatal(err)
	}

	mappings := []Mapping{{
		Key:    "github_token",
		Inject: map[string]string{dest: "oauth_token: {{.Key}}"},
	}}

	InjectAll(map[string]string{"github_token": "ghp_first"}, mappings)

	data, _ := os.ReadFile(dest)
	content := string(data)
	if !strings.HasPrefix(content, "user: marcus\n") {
		t.Fatalf("leading line lost: %q", content)
	}
	if !strings.HasSuffix(content, "\neditor: nvim\n") {
		t.Fatalf("trailing line lost: %q", content)
	}
	if !strings.Contains(content, "oauth_token: ghp_first") {
		t.Fatalf("injected value not present: %q", content)
	}
	if got := countLines(data); got != 3 {
		t.Fatalf("expected 3 lines, got %d (%q)", got, content)
	}
}

// TestPatternAnchor covers the pure helper that derives the static prefix used
// to locate an existing injection on re-runs.
func TestPatternAnchor(t *testing.T) {
	cases := []struct {
		pattern string
		want    string
	}{
		{"oauth_token: {{.Key}}", "oauth_token: "},
		{"token={{.github_token}}", "token="},
		{"no-placeholder", "no-placeholder"},
		{"", ""},
		{"{{.Key}}", ""}, // anchor is the empty prefix — no static text
	}
	for _, c := range cases {
		if got := patternAnchor(c.pattern); got != c.want {
			t.Errorf("patternAnchor(%q) = %q, want %q", c.pattern, got, c.want)
		}
	}
}

// TestReplaceAnchoredLine covers the line-replacement helper.
func TestReplaceAnchoredLine(t *testing.T) {
	if _, ok := replaceAnchoredLine("a\nb\nc", "", "x"); ok {
		t.Error("empty anchor should never match")
	}

	updated, ok := replaceAnchoredLine("user: bob\noauth_token: old\neditor: vim\n", "oauth_token: ", "oauth_token: new")
	if !ok {
		t.Fatal("expected a match")
	}
	want := "user: bob\noauth_token: new\neditor: vim\n"
	if updated != want {
		t.Fatalf("got %q, want %q", updated, want)
	}

	if _, ok := replaceAnchoredLine("nothing here", "missing: ", "x"); ok {
		t.Error("expected no match when anchor absent")
	}
}

// TestInjectOneRefusesSymlinkDest: injection opens and writes the dest
// directly, so a pre-existing symlink at dest would have its target silently
// rewritten (or created, if dangling). injectOne must refuse instead.
func TestInjectOneRefusesSymlinkDest(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "real-gh-hosts")
	if err := os.WriteFile(victim, []byte("oauth_token: old\n"), 0o600); err != nil {
		t.Fatalf("write victim: %v", err)
	}
	dest := filepath.Join(dir, "hosts.yml")
	if err := os.Symlink(victim, dest); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	r := injectOne("github_token", "ghp_new", dest, "oauth_token: {{.Key}}")

	if r.Status != StatusError {
		t.Fatalf("expected StatusError for symlink dest, got %s", r.Status)
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "symlink") {
		t.Fatalf("expected symlink refusal error, got %v", r.Err)
	}
	got, err := os.ReadFile(victim)
	if err != nil {
		t.Fatalf("read victim: %v", err)
	}
	if string(got) != "oauth_token: old\n" {
		t.Fatalf("target was written through the link: %q", got)
	}
}

// TestInjectOneRefusesNonRegularDest: a Unix socket is not a file that secret
// injection can safely read and atomically replace. It must refuse before
// touching the socket path.
func TestInjectOneRefusesNonRegularDest(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "secret.sock")
	listener, err := net.Listen("unix", dest)
	if err != nil {
		t.Skipf("Unix sockets unavailable: %v", err)
	}
	defer listener.Close()

	r := injectOne("token", "secret", dest, "token={{.Key}}")
	if r.Status != StatusError {
		t.Fatalf("expected StatusError for non-regular dest, got %+v", r)
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "not a regular file") {
		t.Fatalf("expected non-regular-file refusal, got %v", r.Err)
	}
	info, err := os.Lstat(dest)
	if err != nil {
		t.Fatalf("socket path disappeared: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket path was replaced: mode=%v", info.Mode())
	}
}

// TestInjectOneRefusesDanglingSymlinkDest: the O_APPEND open would happily
// create the missing target of a dangling link. Refuse, create nothing.
func TestInjectOneRefusesDanglingSymlinkDest(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "hosts.yml")
	phantom := filepath.Join(dir, "gone", "hosts.yml")
	if err := os.Symlink(phantom, dest); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	r := injectOne("github_token", "ghp_new", dest, "oauth_token: {{.Key}}")

	if r.Status != StatusError {
		t.Fatalf("expected StatusError for dangling symlink dest, got %s", r.Status)
	}
	if _, err := os.Lstat(phantom); !os.IsNotExist(err) {
		t.Fatalf("dangling link target was created: %v", err)
	}
}

// TestInjectOneRegularFileStillWorks: the guard must not break the standard
// first-injection and idempotent-re-injection paths on a plain file.
func TestInjectOneRegularFileStillWorks(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "hosts.yml")

	if r := injectOne("github_token", "ghp_first", dest, "oauth_token: {{.Key}}"); r.Status != StatusInjected {
		t.Fatalf("first inject: expected StatusInjected, got %s (%v)", r.Status, r.Err)
	}
	if r := injectOne("github_token", "ghp_second", dest, "oauth_token: {{.Key}}"); r.Status != StatusInjected {
		t.Fatalf("re-inject: expected StatusInjected, got %s (%v)", r.Status, r.Err)
	}
	got, _ := os.ReadFile(dest)
	if string(got) != "oauth_token: ghp_second\n" {
		t.Fatalf("rotation broken: %q", got)
	}
}

// TestInjectOneFreshDestIsOwnerOnly: a dest that doesn't exist yet will hold
// a resolved secret value, so it must be created 0600, not 0644.
func TestInjectOneFreshDestIsOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "fresh.env")

	r := injectOne("token", "tok", dest, "token={{.Key}}")
	if r.Status != StatusInjected {
		t.Fatalf("expected injected, got %+v", r)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("fresh dest mode = %v, want 0600", got)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "token=tok\n" {
		t.Fatalf("content = %q, err = %v", data, err)
	}
}

// TestInjectOneRewriteKeepsModeOnAllThreePaths: every rewrite path (literal
// pattern, anchored line, and the append-after-unmatched-content fallback)
// must keep the dest's own mode instead of resetting it to a constant.
func TestInjectOneRewriteKeepsModeOnAllThreePaths(t *testing.T) {
	cases := []struct {
		name     string
		existing string
		pattern  string
	}{
		{"literal-pattern", "token={{.Key}}\nother=line\n", "token={{.Key}}"},
		{"anchored-line", "export TOKEN=stale\nother=line\n", "export TOKEN={{.Key}}"},
		{"append-fallback", "# unrelated preamble\n", "token={{.Key}}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(dest, []byte(tc.existing), 0o640); err != nil {
				t.Fatal(err)
			}
			r := injectOne("token", "tok", dest, tc.pattern)
			if r.Status != StatusInjected {
				t.Fatalf("expected injected, got %+v", r)
			}
			info, err := os.Stat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o640 {
				t.Fatalf("mode after rewrite = %v, want preserved 0640", got)
			}
		})
	}
}

// TestInjectOneAppendKeepsPriorContent: the append path is a whole-file
// durable rewrite now — if it forgets to carry the existing contents along,
// the file is silently truncated to just the new line.
func TestInjectOneAppendKeepsPriorContent(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "appended.env")
	if err := os.WriteFile(dest, []byte("keep=me\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	r := injectOne("token", "tok", dest, "token={{.Key}}")
	if r.Status != StatusInjected {
		t.Fatalf("expected injected, got %+v", r)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep=me\ntoken=tok\n" {
		t.Fatalf("prior content lost, file = %q", data)
	}
}

// TestInjectOneRefusesTildeDestWhenHomeUnavailable: with the home lookup
// failing, a "~/.foo" dest must be refused — the old expandHome passed it
// through unexpanded and the injection wrote under a literal "~" directory
// relative to the working directory. Plain dests are unaffected.
func TestInjectOneRefusesTildeDestWhenHomeUnavailable(t *testing.T) {
	t.Setenv("HOME", "")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })

	r := injectOne("github_token", "ghp_new", "~/.hosts.yml", "oauth_token: {{.Key}}")
	if r.Status != StatusError {
		t.Fatalf("want StatusError for tilde dest with unavailable home, got %s", r.Status)
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "home directory is unavailable") {
		t.Fatalf("expected home-unavailable refusal, got %v", r.Err)
	}
	if _, err := os.Stat(filepath.Join(work, "~")); err == nil {
		t.Errorf("unexpanded dest was written: %s exists", filepath.Join(work, "~"))
		os.RemoveAll(filepath.Join(work, "~"))
	}

	// The guard keys on the defect: a plain dest still injects.
	plain := filepath.Join(work, "hosts.yml")
	r = injectOne("github_token", "ghp_new", plain, "oauth_token: {{.Key}}")
	if r.Status != StatusInjected {
		t.Fatalf("plain dest should inject unaffected, got %s (%v)", r.Status, r.Err)
	}
	if _, err := os.Stat(plain); err != nil {
		t.Errorf("plain dest missing after inject: %v", err)
	}
}

// TestInjectOneRefusesSelfInjectDest: the engine guard covers configs written
// by hand or by an older nestor that never validated — the append path would
// leave a rendered "key: value" line in nestor.yml and brick the next Load.
func TestInjectOneRefusesSelfInjectDest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, ".config", "nestor", "nestor.yml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := configPathFn
	configPathFn = func() string { return cfgPath }
	defer func() { configPathFn = orig }()

	r := injectOne("tok", "s3cret", cfgPath, "tok: {{.Key}}")

	if r.Status != StatusError {
		t.Fatalf("expected StatusError for self-inject dest, got %s", r.Status)
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "own config file") {
		t.Fatalf("expected config-file refusal error, got %v", r.Err)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "version: 1\n" {
		t.Fatalf("nestor.yml was modified: %q", got)
	}
}

// TestInjectOneRefusesTildeSelfInjectDest: the tilde form resolves to the
// same file and must be caught by the same guard.
func TestInjectOneRefusesTildeSelfInjectDest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, ".config", "nestor", "nestor.yml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := configPathFn
	configPathFn = func() string { return cfgPath }
	defer func() { configPathFn = orig }()

	r := injectOne("tok", "s3cret", "~/.config/nestor/nestor.yml", "tok: {{.Key}}")

	if r.Status != StatusError {
		t.Fatalf("expected StatusError for tilde self-inject dest, got %s", r.Status)
	}
	got, _ := os.ReadFile(cfgPath)
	if string(got) != "version: 1\n" {
		t.Fatalf("nestor.yml was modified: %q", got)
	}
}

// TestInjectOneAllowsSameShapedRegularFile pins the untouched path: a regular
// file that merely sits beside nestor.yml (lookalike name) still injects —
// the guard must key on the real config path, not on the file shape.
func TestInjectOneAllowsSameShapedRegularFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	orig := configPathFn
	configPathFn = func() string { return filepath.Join(dir, ".config", "nestor", "nestor.yml") }
	defer func() { configPathFn = orig }()

	dest := filepath.Join(dir, "creds.conf")
	r := injectOne("tok", "s3cret", dest, "tok: {{.Key}}")

	if r.Status != StatusInjected {
		t.Fatalf("expected StatusInjected for lookalike path, got %s (%v)", r.Status, r.Err)
	}
}

// TestInjectOneRefusesLiveConfigPath: nestor -c /work/my.yml with a mapping
// whose inject target is that same file — validate only knows the XDG shape,
// so without the live-path half of the guard every 'nestor up' appends a
// rendered line to the config it runs from.
func TestInjectOneRefusesLiveConfigPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, "work", "my.yml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := configPathFn
	configPathFn = func() string { return cfgPath }
	defer func() { configPathFn = orig }()

	r := injectOne("tok", "s3cret", cfgPath, "tok: {{.Key}}")

	if r.Status != StatusError {
		t.Fatalf("expected StatusError for live config dest, got %s", r.Status)
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "own config file") {
		t.Fatalf("expected config-file refusal error, got %v", r.Err)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "version: 1\n" {
		t.Fatalf("live config was modified: %q", got)
	}
}

// TestInjectOneRefusesHardLinkToLiveConfig: an alias to the active config has
// a different pathname but the same file identity. Treat it as self-injection
// rather than replacing just one name with a secret-bearing copy.
func TestInjectOneRefusesHardLinkToLiveConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, "work", "my.yml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("version: 1\n")
	if err := os.WriteFile(cfgPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "config-alias.yml")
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

	orig := configPathFn
	configPathFn = func() string { return cfgPath }
	defer func() { configPathFn = orig }()

	r := injectOne("token", "s3cret", alias, "token={{.Key}}")
	if r.Status != StatusError || r.Err == nil || !strings.Contains(r.Err.Error(), "own config file") {
		t.Fatalf("hard-link alias must be refused as the active config, got %+v", r)
	}
	for _, name := range []string{cfgPath, alias} {
		got, err := os.ReadFile(name)
		if err != nil || string(got) != string(original) {
			t.Fatalf("refusal changed %s: bytes=%q err=%v", name, got, err)
		}
	}
}

// TestInjectOneRefusesRelativeConfigDest: a dest typed relative to the cwd
// that lands on the live config file must collide too.
func TestInjectOneRefusesRelativeConfigDest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, "my.yml")
	if err := os.WriteFile(cfgPath, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := configPathFn
	configPathFn = func() string { return cfgPath }
	defer func() { configPathFn = orig }()

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(wd); err != nil {
			t.Fatal(err)
		}
	}()

	r := injectOne("tok", "s3cret", "my.yml", "tok: {{.Key}}")

	if r.Status != StatusError {
		t.Fatalf("expected StatusError for relative config dest, got %s", r.Status)
	}
	got, _ := os.ReadFile(cfgPath)
	if string(got) != "version: 1\n" {
		t.Fatalf("live config was modified: %q", got)
	}
}

// TestInjectOneAllowsConfigPathLookalike pins the untouched path: a file in
// another directory that happens to share the config's basename still
// injects — the guard keys on the resolved live path, not the file name.
func TestInjectOneAllowsConfigPathLookalike(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	other := filepath.Join(dir, "elsewhere")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := configPathFn
	configPathFn = func() string { return filepath.Join(dir, "my.yml") }
	defer func() { configPathFn = orig }()

	dest := filepath.Join(other, "my.yml")
	r := injectOne("tok", "s3cret", dest, "tok: {{.Key}}")

	if r.Status != StatusInjected {
		t.Fatalf("expected StatusInjected for lookalike path, got %s (%v)", r.Status, r.Err)
	}
}

// TestInjectOneRefusesDirectoryDest: a directory at dest fails ReadFile with
// EISDIR, which must refuse the injection — the old append branch rewrote it
// through the durable writer and died far away at the rename with a cryptic
// "file exists" (probed). This is the offline-constructible half of the
// unreadable-dest family; it fails for root too, unlike a mode-000 file.
func TestInjectOneRefusesDirectoryDest(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "confdir")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}

	r := injectOne("github_token", "ghp_new", dest, "oauth_token: {{.Key}}")
	if r.Status != StatusError {
		t.Fatalf("want StatusError for directory dest, got %s", r.Status)
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "read dest") {
		t.Fatalf("expected read-dest refusal, got %v", r.Err)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("directory dest was written into: %d entries appeared", len(entries))
	}

	// The guard keys on the defect: a regular file beside it still injects.
	plain := filepath.Join(dir, "hosts.yml")
	r = injectOne("github_token", "ghp_new", plain, "oauth_token: {{.Key}}")
	if r.Status != StatusInjected {
		t.Fatalf("plain dest should inject unaffected, got %s (%v)", r.Status, r.Err)
	}
	data, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "oauth_token: ghp_new\n" {
		t.Fatalf("plain dest content = %q, want injected line", data)
	}
}

// TestInjectOneRefusesUnreadableDest pins the mode-000 half: a dest that
// exists but can't be read must refuse with its bytes intact — not fall into
// the append branch, which replaces every user line with one injected line
// (probed). Root bypasses mode checks; the directory variant above covers the
// same branch everywhere.
func TestInjectOneRefusesUnreadableDest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode-000 is readable, branch covered by TestInjectOneRefusesDirectoryDest")
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "hosts.yml")
	original := "# my precious config\nfoo: bar\n"
	if err := os.WriteFile(dest, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dest, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dest, 0o600) })

	r := injectOne("github_token", "ghp_new", dest, "oauth_token: {{.Key}}")
	if r.Status != StatusError {
		t.Fatalf("want StatusError for unreadable dest, got %s", r.Status)
	}
	if r.Err == nil || !strings.Contains(r.Err.Error(), "read dest") {
		t.Fatalf("expected read-dest refusal, got %v", r.Err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("dest bytes changed: got %q, want %q", data, original)
	}
}

// TestSetConfigPathFnNilRestoresDefault pins the exported seam's contract:
// nil restores the XDG default (mirrors shell.SetCloneURLFn), a non-nil fn
// replaces it. The CLI wiring (root PersistentPreRun) depends on the nil
// path for tests that run after one which set a custom path.
func TestSetConfigPathFnNilRestoresDefault(t *testing.T) {
	dir := t.TempDir()
	SetConfigPathFn(func() string { return filepath.Join(dir, "custom.yml") })
	if got := configPathFn(); got != filepath.Join(dir, "custom.yml") {
		t.Fatalf("custom fn not installed: %q", got)
	}

	SetConfigPathFn(nil)
	home, _ := os.UserHomeDir()
	want := filepath.Join(home, ".config", "nestor", "nestor.yml")
	if got := configPathFn(); got != want {
		t.Fatalf("nil restore: configPathFn() = %q, want %q", got, want)
	}
}

// TestInjectOneAppendsAfterLineWithoutTrailingNewline: a dest whose last
// line lacks the trailing newline ("export FOO=bar", no \n) had the injected
// line glued onto it on first injection — "export FOO=barexport
// GITHUB_TOKEN=..." — and because the anchor then matched the glued line,
// every later injection (value rotation) appended another glued line
// instead of replacing in place. The append branch must terminate the
// dest's last line before appending; the user's bytes are preserved
// verbatim apart from the added newline.
func TestInjectOneAppendsAfterLineWithoutTrailingNewline(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "env.sh")
	if err := os.WriteFile(dest, []byte("export FOO=bar"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := injectOne("github_token", "ghp_x", dest, "export GITHUB_TOKEN={{.Key}}")
	if r.Status != StatusInjected {
		t.Fatalf("want StatusInjected, got %s (%v)", r.Status, r.Err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	want := "export FOO=bar\nexport GITHUB_TOKEN=ghp_x\n"
	if string(data) != want {
		t.Fatalf("dest = %q, want %q", string(data), want)
	}

	// Rotation replaces the anchored line in place — the previously
	// newline-less file must not grow a second glued line on re-injection.
	r = injectOne("github_token", "ghp_rotated", dest, "export GITHUB_TOKEN={{.Key}}")
	if r.Status != StatusInjected {
		t.Fatalf("rotation: want StatusInjected, got %s (%v)", r.Status, r.Err)
	}
	data, err = os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	want = "export FOO=bar\nexport GITHUB_TOKEN=ghp_rotated\n"
	if string(data) != want {
		t.Fatalf("dest after rotation = %q, want %q", string(data), want)
	}
}
