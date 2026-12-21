package simulate

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/justinstimatze/plancheck/internal/types"
)

func marshalMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

func TestDefaultModelsAreCurrent(t *testing.T) {
	if defaultSonnet != "claude-sonnet-5-6" {
		t.Errorf("defaultSonnet = %q, want claude-sonnet-5-6", defaultSonnet)
	}
	if defaultHaiku != "claude-haiku-5-5" {
		t.Errorf("defaultHaiku = %q, want claude-haiku-5-5", defaultHaiku)
	}
}

// The 5.5 models reject non-default sampling parameters and run adaptive
// thinking when the field is absent, which would spend a 500-token stub
// budget on thinking and leave Content[0] a thinking block.
func TestStubRequestForCurrentModels(t *testing.T) {
	temp := 0.7
	cases := []struct {
		model    string
		thinking string
	}{
		{"claude-haiku-5-5", "disabled"},
		{"claude-sonnet-5-5", "between_tools"},
	}
	for _, c := range cases {
		req := marshalMap(t, newClaudeRequest(c.model, "p", &temp, 500))
		if _, has := req["temperature"]; has {
			t.Errorf("%s: temperature sent, want it dropped", c.model)
		}
		th, _ := req["thinking"].(map[string]any)
		if th["type"] != c.thinking {
			t.Errorf("%s: thinking = %v, want type %q", c.model, req["thinking"], c.thinking)
		}
	}
}

func TestStubRequestForOlderModelKeepsTemperature(t *testing.T) {
	temp := 0.7
	req := marshalMap(t, newClaudeRequest("claude-sonnet-4-6", "p", &temp, 500))
	if req["temperature"] != 0.7 {
		t.Errorf("temperature = %v, want 0.7", req["temperature"])
	}
	if _, has := req["thinking"]; has {
		t.Errorf("thinking = %v, want the field absent", req["thinking"])
	}
}

func TestFirstTextSkipsThinkingBlocks(t *testing.T) {
	var r claudeResponse
	body := `{"content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"func F() {}"}]}`
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatal(err)
	}
	if got := r.firstText(); got != "func F() {}" {
		t.Errorf("firstText = %q, want the text block", got)
	}
}

func TestAgentRequestQuietsThinkingOnSonnet55(t *testing.T) {
	req := marshalMap(t, newAgentRequest("claude-sonnet-5-5", nil, nil, nil))
	th, _ := req["thinking"].(map[string]any)
	if th["type"] != "between_tools" {
		t.Errorf("thinking = %v, want between_tools", req["thinking"])
	}
}

// Sonnet 5.6 returns a 400 for thinking "disabled" and "between_tools".
func TestSonnet56RunsAtLowEffort(t *testing.T) {
	stub := marshalMap(t, newClaudeRequest("claude-sonnet-5-6", "p", nil, 500))
	agent := marshalMap(t, newAgentRequest("claude-sonnet-5-6", nil, nil, nil))
	for name, req := range map[string]map[string]any{"stub": stub, "agent": agent} {
		if _, has := req["thinking"]; has {
			t.Errorf("%s: thinking = %v, want the field absent", name, req["thinking"])
		}
		oc, _ := req["output_config"].(map[string]any)
		if oc["effort"] != "low" {
			t.Errorf("%s: output_config = %v, want effort low", name, req["output_config"])
		}
	}
	if stub["max_tokens"] != float64(500+thinkingHeadroom) {
		t.Errorf("stub max_tokens = %v, want 500 plus headroom", stub["max_tokens"])
	}
}

func TestCostKnowsCurrentModels(t *testing.T) {
	cases := map[string]float64{
		"claude-sonnet-5-6": 2.0 + 10.0,
		"claude-sonnet-5-5": 2.0 + 10.0,
		"claude-haiku-5-5":  0.10 + 0.50,
		"claude-opus-5-5":   4.0 + 20.0,
	}
	for model, want := range cases {
		got := types.EstimateCost(1_000_000, 1_000_000, model)
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: cost = %v, want %v", model, got, want)
		}
	}
}
