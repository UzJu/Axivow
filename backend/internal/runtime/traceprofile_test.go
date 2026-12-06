package runtime

import (
	"encoding/json"
	"testing"
)

// traceProfileProducts 覆盖 ProfilesFor 已注册的全部 Agent 产品。
var traceProfileProducts = []string{
	"claude-code",
	"codex",
	"qoder",
	"qoder-cn",
	"openclaw",
	"workbuddy",
	"hermes",
	"cursor",
	"cline",
	"kilocode",
	"pi",
	"deepseek-harness",
}

func TestTraceProfilesRolesAndPairs(t *testing.T) {
	roleNodeKinds := map[string]string{
		RoleSessionStart:  nodeKindSession,
		RoleSessionEnd:    nodeKindSession,
		RoleTurnStart:     nodeKindTurn,
		RoleTurnEnd:       nodeKindTurn,
		RoleToolStart:     nodeKindTool,
		RoleToolEnd:       nodeKindTool,
		RoleSubagentStart: nodeKindSubagent,
		RoleSubagentEnd:   nodeKindSubagent,
		RolePoint:         nodeKindEvent,
		RoleDecision:      nodeKindPolicy,
	}
	for _, product := range traceProfileProducts {
		profiles := ProfilesFor(product)
		if len(profiles) == 0 {
			t.Fatalf("%s: no profiles", product)
		}
		for _, profile := range profiles {
			if profile.AgentProduct != product {
				t.Fatalf("%s: unexpected profile product %q", product, profile.AgentProduct)
			}
			if len(profile.Events) == 0 {
				t.Fatalf("%s: profile has no events", product)
			}
			seen := make(map[string]bool, len(profile.Events))
			for _, event := range profile.Events {
				if event.Name == "" {
					t.Fatalf("%s: event with empty name", product)
				}
				if seen[event.Name] {
					t.Fatalf("%s/%s: duplicate event name", product, event.Name)
				}
				seen[event.Name] = true
				wantKind, ok := roleNodeKinds[event.Role]
				if !ok {
					t.Fatalf("%s/%s: invalid role %q", product, event.Name, event.Role)
				}
				if event.NodeKind != wantKind {
					t.Fatalf("%s/%s: role %q wants node_kind %q, got %q", product, event.Name, event.Role, wantKind, event.NodeKind)
				}
				if event.PairWith == "" {
					continue
				}
				if event.PairWith == event.Name {
					t.Fatalf("%s/%s: pairs with itself", product, event.Name)
				}
				if !HasEvent(profile, event.PairWith) {
					t.Fatalf("%s/%s: pair_with %q is not a profile event", product, event.Name, event.PairWith)
				}
			}
			for _, event := range profile.Events {
				if event.AliasOf == "" {
					continue
				}
				target, ok := profileEventByName(profile, event.AliasOf)
				if !ok {
					t.Fatalf("%s/%s: alias_of %q is not a profile event", product, event.Name, event.AliasOf)
				}
				if event.Role != RoleToolStart && event.Role != RoleToolEnd {
					t.Fatalf("%s/%s: only tool events may alias another event, got role %q", product, event.Name, event.Role)
				}
				if (event.Role == RoleToolStart) != (target.Role == RoleToolStart) {
					t.Fatalf("%s/%s: alias_of %q has a different interval side", product, event.Name, event.AliasOf)
				}
			}
		}
	}
	if got := ProfilesFor("unknown-product"); len(got) != 0 {
		t.Fatalf("unknown product must return no profiles, got %+v", got)
	}
}

func profileEventByName(profile TraceProfile, name string) (ProfileEvent, bool) {
	for _, event := range profile.Events {
		if event.Name == name {
			return event, true
		}
	}
	return ProfileEvent{}, false
}

// TestCursorProfileAliasEvents 确认 Cursor 的专用工具事件声明为通用调用的
// 别名：一次调用即使同时触发 preToolUse 与 before*，也只投影一个工具项；
// afterFileEdit 不再是读文件的结束事件。
func TestCursorProfileAliasEvents(t *testing.T) {
	profiles := ProfilesFor("cursor")
	if len(profiles) != 1 {
		t.Fatalf("cursor profiles = %d", len(profiles))
	}
	profile := profiles[0]
	for _, tc := range []struct {
		name    string
		role    string
		aliasOf string
		tool    string
	}{
		{"beforeShellExecution", RoleToolStart, "preToolUse", "Shell"},
		{"afterShellExecution", RoleToolEnd, "postToolUse", ""},
		{"beforeMCPExecution", RoleToolStart, "preToolUse", ""},
		{"afterMCPExecution", RoleToolEnd, "postToolUse", ""},
		{"beforeReadFile", RoleToolStart, "preToolUse", "Read"},
	} {
		event, ok := profileEventByName(profile, tc.name)
		if !ok {
			t.Fatalf("%s missing", tc.name)
		}
		if event.Role != tc.role || event.AliasOf != tc.aliasOf || event.ToolName != tc.tool {
			t.Fatalf("%s = %+v", tc.name, event)
		}
	}
	edit, ok := profileEventByName(profile, "afterFileEdit")
	if !ok || edit.Role != RolePoint {
		t.Fatalf("afterFileEdit must stay a point event: %+v", edit)
	}
	read, _ := profileEventByName(profile, "beforeReadFile")
	if read.PairWith != "" {
		t.Fatalf("beforeReadFile must not pair with afterFileEdit: %+v", read)
	}
}

func TestTraceProfileKeyEndEvents(t *testing.T) {
	// 每个产品的关键结束事件必须注册且角色正确。
	cases := []struct {
		product string
		event   string
		role    string
		status  string
	}{
		{"qoder", "Stop", RoleTurnEnd, "ok"},
		{"qoder-cn", "Stop", RoleTurnEnd, "ok"},
		{"openclaw", "agent_end", RoleTurnEnd, "ok"},
		{"openclaw", "after_tool_call", RoleToolEnd, "ok"},
		{"workbuddy", "Stop", RoleTurnEnd, "ok"},
		{"hermes", "post_tool_call", RoleToolEnd, "ok"},
		{"cursor", "postToolUse", RoleToolEnd, "ok"},
		{"cline", "TaskComplete", RoleTurnEnd, "ok"},
		{"kilocode", "tool.execute.after", RoleToolEnd, "ok"},
		{"pi", "turn_end", RoleTurnEnd, "ok"},
	}
	for _, tc := range cases {
		_, event, ok := LookupEvent(ProfilesFor(tc.product), tc.event)
		if !ok {
			t.Fatalf("%s: key end event %q is missing", tc.product, tc.event)
		}
		if event.Role != tc.role {
			t.Fatalf("%s/%s: want role %q, got %q", tc.product, tc.event, tc.role, event.Role)
		}
		if event.EndStatus != tc.status {
			t.Fatalf("%s/%s: want end_status %q, got %q", tc.product, tc.event, tc.status, event.EndStatus)
		}
	}
}

func TestTraceProfileProductMetadata(t *testing.T) {
	// 新追加的产品 Profile 尚未经实际事件验证，但需保持统一的表面与版本。
	cases := []struct {
		product      string
		fidelity     string
		turnBoundary string
		toolPairing  string
		subagentPair string
	}{
		{"qoder", "L3", "event_sequence", "name_lifo", "lifo"},
		{"qoder-cn", "L3", "event_sequence", "name_lifo", "lifo"},
		{"openclaw", "L3", "run_id", "native_id", "agent_id"},
		{"workbuddy", "L3", "generation_id", "name_lifo", "lifo"},
		{"hermes", "L3", "turn_id", "native_id", "agent_id"},
		{"cursor", "L3", "generation_id", "native_id", "agent_id"},
		{"cline", "L2", "event_sequence", "none", "none"},
		{"kilocode", "L2", "event_sequence", "native_id", "none"},
		{"pi", "L3", "event_sequence", "native_id", "none"},
	}
	for _, tc := range cases {
		profiles := ProfilesFor(tc.product)
		if len(profiles) != 1 {
			t.Fatalf("%s: want 1 profile, got %d", tc.product, len(profiles))
		}
		profile := profiles[0]
		if profile.ID != tc.product+"-hook" {
			t.Fatalf("%s: unexpected profile id %q", tc.product, profile.ID)
		}
		if profile.Family != "hook" {
			t.Fatalf("%s: unexpected family %q", tc.product, profile.Family)
		}
		if profile.Verified {
			t.Fatalf("%s: profile must not be marked verified", tc.product)
		}
		if profile.Fidelity != tc.fidelity {
			t.Fatalf("%s: want fidelity %q, got %q", tc.product, tc.fidelity, profile.Fidelity)
		}
		if profile.HookSurface != "cli" {
			t.Fatalf("%s: want hook surface %q, got %q", tc.product, "cli", profile.HookSurface)
		}
		if profile.ProfileVersion != "v1" {
			t.Fatalf("%s: want profile version %q, got %q", tc.product, "v1", profile.ProfileVersion)
		}
		if profile.Pairing.TurnBoundary != tc.turnBoundary ||
			profile.Pairing.ToolPairing != tc.toolPairing ||
			profile.Pairing.SubagentPairing != tc.subagentPair {
			t.Fatalf("%s: unexpected pairing strategy %+v", tc.product, profile.Pairing)
		}
	}
}

func TestLookupEventOrder(t *testing.T) {
	profiles := ProfilesFor("codex")
	profile, event, ok := LookupEvent(profiles, "Interrupt")
	if !ok {
		t.Fatal("Interrupt must be found in the codex profile")
	}
	if profile.AgentProduct != "codex" || event.Role != RoleTurnEnd || event.EndStatus != "interrupted" {
		t.Fatalf("unexpected lookup result: profile=%+v event=%+v", profile, event)
	}
	if _, _, ok := LookupEvent(profiles, "StopFailure"); ok {
		t.Fatal("StopFailure is not a codex event and must not be found")
	}
}

func TestProfilesSerializeToJSON(t *testing.T) {
	profiles := ProfilesFor("claude-code")
	raw, err := json.Marshal(profiles)
	if err != nil {
		t.Fatalf("marshal profiles: %v", err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal profiles: %v", err)
	}
	if len(decoded) != 2 {
		t.Fatalf("want hook + mods profiles, got %d", len(decoded))
	}
	var profile map[string]any
	for _, item := range decoded {
		if item["profile_id"] == "claude-code-hook" {
			profile = item
		}
	}
	if profile == nil {
		t.Fatalf("claude-code-hook profile missing: %+v", decoded)
	}
	if profile["profile_id"] != "claude-code-hook" || profile["agent_product"] != "claude-code" {
		t.Fatalf("unexpected profile identity: %+v", profile)
	}
	if profile["hook_surface"] != "cli" || profile["profile_version"] != "v1" {
		t.Fatalf("unexpected hook surface/version: %+v", profile)
	}
	pairing, ok := profile["pairing"].(map[string]any)
	if !ok {
		t.Fatalf("missing pairing strategy: %+v", profile)
	}
	if pairing["turn_boundary"] != "event_sequence" ||
		pairing["tool_pairing"] != "name_lifo" ||
		pairing["subagent_pairing"] != "lifo" {
		t.Fatalf("unexpected pairing strategy: %+v", pairing)
	}
}

func TestClaudeModsProfileIntervals(t *testing.T) {
	var mods *TraceProfile
	profiles := ProfilesFor("claude-code")
	for i := range profiles {
		if profiles[i].Family == "mods" {
			mods = &profiles[i]
		}
	}
	if mods == nil {
		t.Fatal("claude-code must include the mods profile")
	}
	if mods.Verified || mods.Fidelity != "L2" || mods.HookSurface != "plugin" || !mods.PointFallback {
		t.Fatalf("unexpected mods metadata: %+v", mods)
	}
	byName := map[string]ProfileEvent{}
	for _, event := range mods.Events {
		byName[event.Name] = event
	}
	if byName["session.start"].Role != RoleSessionStart ||
		byName["session.end"].Role != RoleSessionEnd ||
		byName["turn.start"].Role != RoleTurnStart ||
		byName["turn.complete"].Role != RoleTurnEnd {
		t.Fatalf("mods session/turn intervals missing: %+v", byName)
	}
	if byName["tool.call"].Role != RolePoint || byName["turn.step"].Role != RolePoint {
		t.Fatalf("mods tool/step events must stay point events: %+v", byName)
	}
}

func TestLookupEventModsPointFallback(t *testing.T) {
	profiles := ProfilesFor("claude-code")
	profile, event, ok := LookupEvent(profiles, "agent.offer")
	if !ok || profile.Family != "mods" || event.Role != RolePoint {
		t.Fatalf("dot-separated Mods event must fall back to a point event: %+v %+v %v", profile, event, ok)
	}
	if _, _, ok := LookupEvent(profiles, "UnknownHookEvent"); ok {
		t.Fatal("unknown hook events must remain unknown")
	}
}
