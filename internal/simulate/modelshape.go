package simulate

import "strings"

// Default models for the LLM paths. Each is overridable through its
// PLANCHECK_*_MODEL variable.
const (
	defaultSonnet = "claude-sonnet-5-6"
	defaultHaiku  = "claude-haiku-5-5"
)

// samplingModels accept a non-default temperature. Later models return a 400
// for one, so the request drops it and the ensemble draws at the default.
var samplingModels = []string{
	"claude-3", "claude-sonnet-4", "claude-haiku-4",
	"claude-opus-4-1", "claude-opus-4-5", "claude-opus-4-6", "claude-opus-4-2025",
}

func samplingAllowed(model string) bool {
	for _, p := range samplingModels {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

// quietThinking turns thinking as far down as the model allows. Without it
// the 5.5 models run adaptive thinking, which spends a small max_tokens
// budget before any text. Sonnet 5.5 returns a 400 for "disabled" and takes
// "between_tools" instead. Sonnet 5.6 returns a 400 for both and is quieted by
// quietEffort. Older models get no field.
func quietThinking(model string) map[string]any {
	switch {
	case strings.HasPrefix(model, "claude-sonnet-5-6"):
		return nil
	case strings.HasPrefix(model, "claude-sonnet-5-5"):
		return map[string]any{"type": "between_tools"}
	case strings.HasPrefix(model, "claude-haiku-5-5"),
		strings.HasPrefix(model, "claude-sonnet-5"):
		return map[string]any{"type": "disabled"}
	}
	return nil
}

// thinkingHeadroom keeps a low-effort thinking block from using up a small
// max_tokens. It raises a cap; unused tokens cost nothing.
const thinkingHeadroom = 1024

// quietEffort is the output_config for a model whose thinking has no off
// switch, and the max_tokens to add because it can still think.
func quietEffort(model string) (map[string]any, int) {
	if strings.HasPrefix(model, "claude-sonnet-5-6") {
		return map[string]any{"effort": "low"}, thinkingHeadroom
	}
	return nil, 0
}

func newClaudeRequest(model, prompt string, temp *float64, maxTokens int) claudeRequest {
	if !samplingAllowed(model) {
		temp = nil
	}
	effort, headroom := quietEffort(model)
	return claudeRequest{
		Model:        model,
		MaxTokens:    maxTokens + headroom,
		Messages:     []claudeMessage{{Role: "user", Content: prompt}},
		Temperature:  temp,
		Thinking:     quietThinking(model),
		OutputConfig: effort,
	}
}

// firstText returns the first text block, skipping any thinking blocks the
// model put ahead of it.
func (r claudeResponse) firstText() string {
	for _, b := range r.Content {
		if b.Type == "text" {
			return b.Text
		}
	}
	return ""
}

func newAgentRequest(model string, system []systemBlock, messages []map[string]interface{}, tools []agentTool) agentAPIRequest {
	effort, _ := quietEffort(model)
	return agentAPIRequest{
		Model:        model,
		MaxTokens:    8192,
		System:       system,
		Messages:     messages,
		Tools:        tools,
		Thinking:     quietThinking(model),
		OutputConfig: effort,
	}
}
