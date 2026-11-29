package forecast

import (
	"os"
	"testing"

	"github.com/justinstimatze/plancheck/internal/testutil"
)

// TestMain drops inherited GIT_* variables so tests that run git act on
// their temp repos, not the repo a pre-commit hook is running in.
func TestMain(m *testing.M) {
	testutil.DropGitEnv()
	os.Exit(m.Run())
}
