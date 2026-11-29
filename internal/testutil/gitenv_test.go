package testutil

import (
	"os"
	"testing"
)

// A git hook exports GIT_DIR and GIT_INDEX_FILE. Tests that run git in a
// temp repo inherit them and act on the repo being committed to instead.
func TestDropGitEnvClearsHookVariables(t *testing.T) {
	for _, k := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE"} {
		t.Setenv(k, "/decoy")
	}
	t.Setenv("HOME_UNRELATED", "kept")
	DropGitEnv()
	for _, k := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Errorf("%s = %q after DropGitEnv, want unset", k, v)
		}
	}
	if os.Getenv("HOME_UNRELATED") != "kept" {
		t.Error("DropGitEnv removed a variable outside GIT_*")
	}
}
