package vcs

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBranchDetachedAndInvalidHead(t *testing.T) {
	if !gitAvailable(t) {
		return
	}

	t.Run("detached is a valid empty branch", func(t *testing.T) {
		dir := t.TempDir()
		if err := Init(dir); err != nil {
			t.Fatalf("Init: %v", err)
		}
		commitFile(t, dir, "nestor.yml", "version: 1\n", "initial")
		if out, err := exec.Command("git", "-C", dir, "checkout", "--detach", "HEAD").CombinedOutput(); err != nil {
			t.Fatalf("detach HEAD: %v (%s)", err, out)
		}
		headPath := filepath.Join(dir, ".git", "HEAD")
		before, err := os.ReadFile(headPath)
		if err != nil {
			t.Fatal(err)
		}

		branch, err := Branch(dir)
		if err != nil || branch != "" {
			t.Fatalf("Branch(detached) = %q, %v; want empty branch, nil error", branch, err)
		}
		after, err := os.ReadFile(headPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before) {
			t.Errorf("Branch changed detached HEAD: before %q, after %q", before, after)
		}
	})

	t.Run("invalid HEAD refuses alignment without rewriting it", func(t *testing.T) {
		remote := initRemoteRepo(t)
		if remote == "" {
			return
		}
		seed := t.TempDir()
		if err := Init(seed); err != nil {
			t.Fatalf("Init seed: %v", err)
		}
		commitFile(t, seed, "nestor.yml", "version: 1\n", "seed")
		if err := SetRemote(seed, "origin", remote); err != nil {
			t.Fatalf("SetRemote seed: %v", err)
		}
		if err := Push(seed, "origin"); err != nil {
			t.Fatalf("Push seed: %v", err)
		}

		dir := t.TempDir()
		if err := Init(dir); err != nil {
			t.Fatalf("Init local: %v", err)
		}
		if err := SetRemote(dir, "origin", remote); err != nil {
			t.Fatalf("SetRemote local: %v", err)
		}
		if branch := RemoteDefaultBranch(dir, "origin"); branch == "" {
			t.Fatal("fixture error: remote should advertise its single branch")
		}
		headPath := filepath.Join(dir, ".git", "HEAD")
		broken := []byte("ref: refs/heads/..invalid\n")
		if err := os.WriteFile(headPath, broken, 0o644); err != nil {
			t.Fatalf("write invalid HEAD: %v", err)
		}
		if !IsRepo(dir) {
			t.Fatal("fixture error: Git still recognizes this as a repository")
		}

		err := EnsureUnbornAligned(dir, "origin")
		if err == nil {
			t.Error("EnsureUnbornAligned accepted an invalid HEAD as unborn")
		}
		after, readErr := os.ReadFile(headPath)
		if readErr != nil {
			t.Fatalf("read HEAD after refusal: %v", readErr)
		}
		if string(after) != string(broken) {
			t.Errorf("invalid HEAD was rewritten: got %q, want %q", after, broken)
		}
	})
}
