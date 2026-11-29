package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/justinstimatze/plancheck/internal/history"
)

func TestHandleCheckPlan_WritesNoDebugFile(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("PLANCHECK_NO_LLM", "1")
	t.Setenv("PLANCHECK_NO_SPIKE", "1")
	t.Setenv("PLANCHECK_NOHISTORY", "1")
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := t.TempDir()
	orig := history.ProjectDirFn
	history.ProjectDirFn = func(string) string { return store }
	t.Cleanup(func() { history.ProjectDirFn = orig })

	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{
		"cwd":       repo,
		"plan_json": `{"objective":"tidy main","filesToModify":["main.go"],"steps":["edit main.go"]}`,
	}
	res, err := handleCheckPlan(context.Background(), req)
	if err != nil || res == nil || res.IsError {
		t.Fatalf("handleCheckPlan: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".plancheck-debug.json")); !os.IsNotExist(err) {
		t.Fatalf("check_plan left .plancheck-debug.json in the target repo (stat err=%v)", err)
	}
}
