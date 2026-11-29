package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/justinstimatze/plancheck/internal/history"
	"github.com/justinstimatze/plancheck/internal/types"
)

// GateCmd implements the ExitPlanMode PreToolUse hook.
// It enforces that check_plan was called and the plan was verified
// with enough iterations for its complexity before allowing exit.
//
// Flow:
//  1. Model writes plan, calls check_plan → probes run
//  2. Model tries ExitPlanMode → gate blocks, says "verify the plan"
//  3. Model traces forward/backward, fixes disagreements, re-runs check_plan
//  4. For complex plans (>10 steps/files): gate blocks again for subdivision
//  5. Model subdivides, re-runs check_plan → gate allows
type GateCmd struct{}

// hookInput is the JSON structure Claude Code passes to PreToolUse hooks on stdin.
type hookInput struct {
	SessionID string                 `json:"session_id"`
	Cwd       string                 `json:"cwd"`
	ToolName  string                 `json:"tool_name"`
	ToolInput map[string]interface{} `json:"tool_input"`
}

// gateState tracks iteration across ExitPlanMode attempts within a session.
type gateState struct {
	Attempts   int      `json:"attempts"`
	ChecksSeen []string `json:"checksSeen"`
	Complexity int      `json:"complexity"` // max(steps, files touched)
	PlanHash   string   `json:"planHash"`   // detects plan rewrites → reset state
	// ObjectiveHash and Files tell a refined plan from a rewritten one.
	ObjectiveHash string   `json:"objectiveHash,omitempty"`
	Files         []string `json:"files,omitempty"`
}

// minFileOverlap is the Jaccard overlap between consecutive plans' file sets
// below which the gate treats the plan as rewritten.
const minFileOverlap = 0.5

// gateDecision is the result of evaluating the gate logic.
type gateDecision struct {
	Allow   bool
	Message string
}

func (c *GateCmd) Run() error {
	if isDisabled() {
		return nil
	}

	data, err := io.ReadAll(os.Stdin)
	if err != nil || len(data) == 0 {
		return nil // no input — allow gracefully
	}

	var input hookInput
	if json.Unmarshal(data, &input) != nil {
		return nil // unparseable — allow gracefully
	}

	sessionID := input.SessionID
	if sessionID == "" {
		sessionID = os.Getenv("CLAUDE_SESSION_ID")
	}
	if sessionID == "" {
		sessionID = "nosession"
	}

	cwd := input.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	cwd, _ = filepath.Abs(cwd)

	// Store gate state in the project directory (~/.plancheck/projects/<hash>/)
	// rather than /tmp, which may not persist across hook invocations due to
	// sandbox isolation. See https://github.com/justinstimatze/plancheck/issues/1
	projDir := history.ProjectDirFn(cwd)
	_ = os.MkdirAll(projDir, 0o700)
	stateFile := filepath.Join(projDir, fmt.Sprintf("gate-%s.json", sessionID))

	decision := evaluateGate(cwd, stateFile)
	if decision.Allow {
		os.Remove(stateFile)
		return nil
	}
	fmt.Fprintln(os.Stderr, decision.Message)
	os.Exit(2)
	return nil // unreachable
}

// planRewritten reports whether result describes a different plan from the
// one state has been counting checks for.
func planRewritten(state gateState, result types.PlanCheckResult) bool {
	if result.ObjectiveHash != "" && state.ObjectiveHash != "" {
		if result.ObjectiveHash != state.ObjectiveHash {
			return true
		}
		return jaccard(state.Files, result.PlanFiles) < minFileOverlap
	}
	return result.PlanHash != "" && state.PlanHash != "" && result.PlanHash != state.PlanHash
}

// jaccard returns |a∩b| / |a∪b|, and 1 when both sets are empty.
func jaccard(a, b []string) float64 {
	set := make(map[string]bool, len(a))
	for _, f := range a {
		set[f] = true
	}
	union := len(set)
	inter := 0
	seen := make(map[string]bool, len(b))
	for _, f := range b {
		if seen[f] {
			continue
		}
		seen[f] = true
		if set[f] {
			inter++
		} else {
			union++
		}
	}
	if union == 0 {
		return 1
	}
	return float64(inter) / float64(union)
}

// requiredChecks returns the number of distinct check_plan runs needed
// based on plan complexity. More complex plans need more verification rounds.
func requiredChecks(complexity int) int {
	if complexity <= 4 {
		return 1 // trivial: single check sufficient
	}
	if complexity <= 10 {
		return 2 // forward + backward + compare
	}
	if complexity <= 20 {
		return 3 // + 1 subdivision round
	}
	return 4 // + 2 subdivision rounds
}

// evaluateGate contains the testable gate logic.
func evaluateGate(cwd, stateFile string) gateDecision {
	var state gateState
	if data, err := os.ReadFile(stateFile); err == nil {
		_ = json.Unmarshal(data, &state)
	}
	state.Attempts++

	// Check if check_plan has been called for this project
	checkID := history.LoadLastCheckID(cwd)
	if checkID == "" {
		if state.Attempts >= 3 {
			// Graceful degradation: allow after 3 attempts with no probes.
			// Covers non-code plans and environments where check_plan isn't available.
			return gateDecision{Allow: true}
		}
		saveGateState(stateFile, state)
		return gateDecision{
			Allow:   false,
			Message: "BLOCKED: call check_plan before exiting plan mode. Serialize the plan as ExecutionPlan JSON and call the check_plan MCP tool.",
		}
	}

	// Load the actual check results
	result, err := history.LoadCheckResult(cwd)
	if err != nil {
		// Can't load results — allow gracefully
		return gateDecision{Allow: true}
	}

	// Novel work: novelty high enough (>= 0.5, the point where epistemic
	// uncertainty becomes "wide") that re-running the structural probes surfaces
	// no new signal — the reference graph has little to predict for mostly-new
	// code. In this regime extra verification ROUNDS and counter resets only spin
	// the agent, so we don't let novelty inflate the round count and don't reset
	// the count on plan edits (which would punish the agent for improving the
	// plan). This single threshold replaces the old split where the novelty bump
	// fired at 0.5 but the protections only kicked in at 0.7, leaving the 0.5–0.7
	// band with the bump AND the reset — a convergence treadmill. See
	// docs/feedback-2026-05-26-greenfield-gate-loop.md and
	// docs/feedback-2026-05-28-novel-band-gate-loop.md.
	novel := result.Novelty != nil && result.Novelty.Score >= 0.5
	// exploratory: almost entirely new (>= 0.7). Same gate behavior as novel;
	// only the block-message wording is stronger ("prediction unavailable").
	exploratory := result.Novelty != nil && result.Novelty.Score >= 0.7

	// Detect plan rewrites and reset iteration state, so stale findings don't
	// block the new plan. A plan counts as rewritten when its objective changes
	// or its file set is mostly replaced (Jaccard overlap < minFileOverlap).
	// Adding or dropping a few files in response to a finding is refinement and
	// keeps the round count. Results from before ObjectiveHash existed fall back
	// to the plan hash. On novel work the reset is skipped: findings are
	// recomputed fresh each check, so resetting only re-runs the round count and
	// rewards NOT refining.
	if !novel && planRewritten(state, result) {
		state.ChecksSeen = nil
		state.Complexity = 0
	}
	if result.PlanHash != "" {
		state.PlanHash = result.PlanHash
	}
	if result.ObjectiveHash != "" {
		state.ObjectiveHash = result.ObjectiveHash
		state.Files = result.PlanFiles
	}

	// Block on missing files — ground-truth findings the plan must fix
	if len(result.MissingFiles) > 0 {
		saveGateState(stateFile, state)
		msg := fmt.Sprintf("BLOCKED: %d missing file(s) in plan:", len(result.MissingFiles))
		for _, mf := range result.MissingFiles {
			msg += fmt.Sprintf("\n  - %s (%s): %s", mf.File, mf.List, mf.Suggestion)
		}
		msg += "\nFix the plan and re-run check_plan."
		return gateDecision{Allow: false, Message: msg}
	}

	// Count high-confidence comod gaps (warn but don't permanently block).
	// Comod gaps block on the FIRST attempt to force the model to review them,
	// but the iteration counter still advances so the gate eventually allows.
	// Missing files (above) are the only permanent hard blocker.
	var highConfUnacked []types.ComodGap
	for _, gap := range result.ComodGaps {
		if gap.Confidence == "high" && !gap.Acknowledged && !gap.Hub {
			highConfUnacked = append(highConfUnacked, gap)
		}
	}

	// Record this check if we haven't seen it before
	seen := false
	for _, id := range state.ChecksSeen {
		if id == checkID {
			seen = true
			break
		}
	}
	if !seen {
		state.ChecksSeen = append(state.ChecksSeen, checkID)
		// Update complexity from latest check result
		steps := result.PlanStats.Steps
		files := result.PlanStats.FilesToModify + result.PlanStats.FilesToCreate
		if files > steps {
			state.Complexity = files
		} else {
			state.Complexity = steps
		}
	}

	// Adjust required checks based on forecast risk and novelty
	required := requiredChecks(state.Complexity)

	if novel {
		// Cap at 2 and skip the forecast/novelty bumps: on novel work more rounds
		// add no structural signal (the reference graph can't predict mostly-new
		// code). Two checks = one substantive pass + one confirm. Novelty therefore
		// never INCREASES the round count — it only caps it; the old novelty bump
		// is removed entirely (it only ever fired in this same >= 0.5 band).
		if required > 2 {
			required = 2
		}
	} else {
		// High-risk forecast → require extra round
		if result.Forecast != nil && result.Forecast.PFailed > 0.4 && required < 4 {
			required++
		}
	}

	checksCompleted := len(state.ChecksSeen)

	if checksCompleted < required {
		saveGateState(stateFile, state)
		var msg string
		if novel {
			msg = noveltyBlockedMessage(checksCompleted, required, exploratory)
		} else {
			msg = phaseMessage(checksCompleted, required, state.Complexity)
		}

		// Add comod gap context on first block only
		if len(highConfUnacked) > 0 && checksCompleted <= 1 {
			msg += fmt.Sprintf("\n\nCo-mod: %d high-confidence gap(s) — review each and either add it to filesToModify or, if it's genuinely unrelated, acknowledge it by adding an \"acknowledgedComod\" map entry (file → reason) to your plan JSON:", len(highConfUnacked))
			shown := highConfUnacked
			if len(shown) > 5 {
				shown = shown[:5]
			}
			for _, gap := range shown {
				msg += fmt.Sprintf("\n  - %s co-changes with %s %d%% of the time", gap.ComodFile, gap.PlanFile, int(gap.Frequency*100+0.5))
			}
			if len(highConfUnacked) > 5 {
				msg += fmt.Sprintf("\n  ... and %d more", len(highConfUnacked)-5)
			}
		}

		// Add forecast context to block message
		if result.Forecast != nil && result.Forecast.PFailed > 0.3 {
			msg += fmt.Sprintf("\n\nForecast: %.0f%% risk of significant rework (based on %d similar plans). %s",
				result.Forecast.PFailed*100, result.Forecast.BasedOn, result.Forecast.Summary)
		}

		// Add novelty context (skipped on novel work: noveltyBlockedMessage already
		// explains the regime, and the stock "subdivide and re-forecast" guidance
		// would contradict the "edits won't reset" release condition).
		if !novel && result.Novelty != nil && result.Novelty.Score > 0.4 {
			msg += fmt.Sprintf("\n\nNovelty: %s (%s). %s",
				result.Novelty.Label, result.Novelty.Uncertainty, result.Novelty.Guidance)
		}

		if summary := findingsSummary(result); summary != "" {
			msg += "\n\nFindings from last check:\n" + summary
		}
		return gateDecision{
			Allow:   false,
			Message: msg,
		}
	}

	// Enough checks completed — allow
	return gateDecision{Allow: true}
}

// noveltyBlockedMessage explains the release condition on novel work where the
// reference graph has little to predict, so the agent doesn't fight a counter it
// can't satisfy by adding structural signal that doesn't exist. The count does
// not reset on plan edits, so the message says so explicitly. exploratory uses
// stronger wording (>= 0.7: prediction unavailable) than the 0.5–0.7 novel band
// (prediction only partial).
func noveltyBlockedMessage(checksCompleted, required int, exploratory bool) string {
	remaining := required - checksCompleted
	regime := "novel work — the reference graph only partially covers this (mostly new code)"
	if exploratory {
		regime = "novel work — structural prediction unavailable (almost entirely new code the reference graph can't predict)"
	}
	return fmt.Sprintf(
		"BLOCKED: %s. "+
			"%d more check(s) to confirm convergence; editing the plan will NOT reset this count. "+
			"Trace forward from the current state and backward from the goal, fix any disagreements, then re-run check_plan. "+
			"Release condition: zero missing-file findings + %d checks.",
		regime, remaining, required)
}

// phaseMessage returns the appropriate block message for the current verification phase.
func phaseMessage(checksCompleted, required, complexity int) string {
	remaining := required - checksCompleted

	switch checksCompleted {
	case 1:
		if remaining > 1 {
			return fmt.Sprintf(
				"BLOCKED: verify the plan (%d steps/files — %d verification rounds remaining). "+
					"Trace it forward from current state and backward from the goal. "+
					"Compare where they meet — fix any disagreements. Then re-run check_plan. "+
					"(Changing the objective or replacing most of the file set resets this count; adding or dropping a few files and wording/step edits don't. If the plan is final, re-run check_plan as-is to confirm.)",
				complexity, remaining)
		}
		return "BLOCKED: verify the plan before exiting. " +
			"Trace it forward from current state and backward from the goal. " +
			"Compare where they meet — fix any disagreements. Then re-run check_plan and try ExitPlanMode again."
	case 2:
		return "BLOCKED: subdivide — the plan needs more verification. " +
			"Pick a midpoint in the largest gap between your forward and backward traces. " +
			"Trace forward and backward from that midpoint. Fix disagreements, then re-run check_plan."
	default:
		return "BLOCKED: verify the remaining segments. " +
			"Compare adjacent traces, fix any disagreements, then re-run check_plan."
	}
}

// findingsSummary returns a short text summary of actionable findings from a check result.
func findingsSummary(result types.PlanCheckResult) string {
	var lines []string
	for _, cg := range result.ComodGaps {
		if cg.Hub || cg.Acknowledged {
			continue
		}
		lines = append(lines, fmt.Sprintf("  - comod gap: %s is often modified with %s — %s", cg.ComodFile, cg.PlanFile, cg.Suggestion))
	}
	for _, s := range result.Signals {
		lines = append(lines, fmt.Sprintf("  - %s: %s", s.Probe, s.Message))
	}
	for _, c := range result.Critique {
		lines = append(lines, fmt.Sprintf("  - %s", c))
	}
	// Cap at 8 lines to keep messages scannable
	if len(lines) > 8 {
		lines = append(lines[:8], fmt.Sprintf("  ... and %d more (use get_check_details for full list)", len(lines)-8))
	}
	var out string
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}

func saveGateState(path string, state gateState) {
	data, _ := json.Marshal(state)
	_ = os.WriteFile(path, data, 0o600)
}
