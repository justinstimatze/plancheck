package testutil

import (
	"os"
	"strings"
)

// DropGitEnv unsets every GIT_* variable in the test process. A git hook
// exports GIT_DIR, GIT_INDEX_FILE and others; a test that runs git in a temp
// repo would inherit them and write to the repo being committed to instead.
// Call it first in TestMain of any package whose tests run git.
func DropGitEnv() {
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "GIT_") {
			_ = os.Unsetenv(k)
		}
	}
}
