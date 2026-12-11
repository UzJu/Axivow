package runtime

import "testing"

// Agent 在 agent/internal/modsbridge/normalize.go 把部分 Mods 事件改名为
// Mods*。Backend 不能导入 agent 包，这里锁定实际写入 runtime_events 的
// native_event_name，防止 Profile 只登记原始名导致真实事件被当成“尚未识别”。
func TestClaudeModsProfileDeclaresNormalizedEventNames(t *testing.T) {
	profiles := []TraceProfile{claudeModsProfile()}
	names := []string{
		"ModsToolCall", "ModsToolCheck", "ModsToolDescribe",
		"ModsTurnStart", "ModsTurnStep", "ModsTurnComplete",
		"ModsAgentSpawn", "ModsSessionUsage",
		"ModsPromptSubmit", "ModsPromptFill", "ModsPromptSuggest", "ModsPromptEdit",
		"ModsPromptAutocomplete", "ModsPromptCompose", "ModsPromptSection",
		"ModsPromptContext", "ModsPromptAttachment", "ModsPromptMention", "ModsPromptRead",
	}
	for _, name := range names {
		if _, _, ok := LookupEvent(profiles, name); !ok {
			t.Errorf("Mods Profile 缺少规范化事件 %q", name)
		}
	}
}

func TestClaudeModsProfileDeclaresEveryRegisteredEvent(t *testing.T) {
	profile := claudeModsProfile()
	seen := map[string]bool{}
	for _, event := range profile.Events {
		if seen[event.Name] {
			t.Errorf("Mods Profile 重复声明事件 %q", event.Name)
		}
		seen[event.Name] = true
	}
	// 未做名称规范化、按原样上报的官方事件也必须进入目录。
	for _, name := range []string{
		"session.start", "session.end", "session.append", "session.measure",
		"ui.render", "ui.input", "fs.read", "http.fetch", "process.run",
		"model.complete", "mcp.call", "store.set", "env.get", "clock.now",
		"telemetry.log", "audio.speak",
	} {
		if !seen[name] {
			t.Errorf("Mods Profile 缺少官方事件 %q", name)
		}
	}
}
