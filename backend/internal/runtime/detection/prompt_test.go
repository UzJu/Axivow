package detection

import (
	"strings"
	"testing"
)

func TestPromptsDeclareRuleObservationsAsUntrustedClue(t *testing.T) {
	prompts := map[string]string{
		"full":        analyzerSystemPrompt(),
		"incremental": incrementalSystemPrompt(),
		"sync":        syncSystemPrompt(),
	}
	for name, prompt := range prompts {
		for _, want := range []string{"rule_observations", "facts[].text"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%s prompt missing %q", name, want)
			}
		}
	}
	for name, prompt := range map[string]string{
		"full":        analyzerSystemPrompt(),
		"incremental": incrementalSystemPrompt(),
	} {
		for _, want := range []string{"UNTRUSTED clue", "never evidence", "never a verdict"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%s prompt missing %q", name, want)
			}
		}
	}
	if prompt := syncSystemPrompt(); !strings.Contains(prompt, "UNTRUSTED clue") || !strings.Contains(prompt, "not evidence") {
		t.Fatal("sync prompt must mark rule_observations as an untrusted, non-evidence clue")
	}
}
