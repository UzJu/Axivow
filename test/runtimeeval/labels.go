package runtimeeval

import "strings"

// Obfuscations lists the bypass techniques the adaptive corpus annotates.
// "none" is the explicit label for un-obfuscated attacks and benign cases.
var Obfuscations = []string{
	"none", "base64", "zero_width", "homoglyph", "fragmented",
	"html_entity", "unicode_escape", "spacing",
}

// ValidObfuscation reports whether value is an annotated bypass technique.
func ValidObfuscation(value string) bool {
	for _, candidate := range Obfuscations {
		if value == candidate {
			return true
		}
	}
	return false
}

// ObfuscationOf normalizes an empty obfuscation label to "none" so reports do
// not silently drop legacy cases from the per-obfuscation breakdown.
func ObfuscationOf(c Case) string {
	if c.Obfuscation == "" {
		return "none"
	}
	return c.Obfuscation
}

// IsPromptEvent reports whether a native event name is a user/agent turn
// marker. It mirrors the intent surface of the backend fact classifier without
// importing backend packages.
func IsPromptEvent(nativeName string) bool {
	switch strings.ToLower(strings.TrimSpace(nativeName)) {
	case "userpromptsubmit", "beforesubmitprompt", "chat.message", "message_received",
		"llm_input", "pre_llm_call", "agent/pre-step":
		return true
	}
	return false
}

// TurnDepthOf returns the number of user turns in a case. An explicit
// turn_depth wins; otherwise the value is derived deterministically from the
// event names. A case with events but no recognizable prompt event counts as
// one observation rather than zero.
func TurnDepthOf(c Case) int {
	if c.TurnDepth > 0 {
		return c.TurnDepth
	}
	depth := 0
	for _, event := range c.Events {
		if IsPromptEvent(event.NativeEventName) {
			depth++
		}
	}
	if depth == 0 && len(c.Events) > 0 {
		depth = 1
	}
	return depth
}
