package history

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestResolveProjectCwd_SubdirMapsToRepoRoot(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	sub := filepath.Join(repo, "web")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	if got := ResolveProjectCwd(sub); got != repo {
		t.Fatalf("ResolveProjectCwd(%q) = %q, want %q", sub, got, repo)
	}

	// The real store key: a check saved from the repo root is found from web/.
	t.Setenv("HOME", t.TempDir())
	if a, b := defaultProjectDir(repo), defaultProjectDir(sub); a != b {
		t.Fatalf("store dirs differ: root %q, subdir %q", a, b)
	}
}

func TestResolveProjectCwd_OutsideRepoKeepsCwd(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	if got := ResolveProjectCwd(dir); got != dir {
		t.Fatalf("ResolveProjectCwd(%q) = %q, want it unchanged", dir, got)
	}
}
