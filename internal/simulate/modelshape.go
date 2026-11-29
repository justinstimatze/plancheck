package simulate

import "strings"

// Default models for the LLM paths. Each is overridable through its
// PLANCHECK_*_MODEL variable.
const (
	defaultSonnet = "claude-sonnet-5-5"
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
// "between_tools" instead. Older models get no field.
func quietThinking(model string) map[string]any {
	switch {
	case strings.HasPrefix(model, "claude-sonnet-5-5"):
		return map[string]any{"type": "between_tools"}
	case strings.HasPrefix(model, "claude-haiku-5-5"),
		strings.HasPrefix(model, "claude-sonnet-5"):
		return map[string]any{"type": "disabled"}
	}
	return nil
}

func newClaudeRequest(model, prompt string, temp *float64, maxTokens int) claudeRequest {
	if !samplingAllowed(model) {
		temp = nil
	}
	return claudeRequest{
		Model:       model,
		MaxTokens:   maxTokens,
		Messages:    []claudeMessage{{Role: "user", Content: prompt}},
		Temperature: temp,
		Thinking:    quietThinking(model),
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
	return agentAPIRequest{
		Model:     model,
		MaxTokens: 8192,
		System:    system,
		Messages:  messages,
		Tools:     tools,
		Thinking:  quietThinking(model),
	}
}
