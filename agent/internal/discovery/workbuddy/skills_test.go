package workbuddy

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestSkillsParseFrontmatterAcrossRoots(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	root := filepath.Join(home, ".workbuddy")

	writeFixture(t, filepath.Join(root, "skills", "user-skill", "SKILL.md"),
		"---\nname: user-skill\ndescription: \"用户技能\"\nallowed-tools: [Read, Bash]\nhooks: {}\ncontext: project\n---\nbody\n")
	writeFixture(t, filepath.Join(root, "connectors", "skills", "connector-skill", "SKILL.md"),
		"---\nname: connector-skill\n---\n")
	writeFixture(t, filepath.Join(home, ".agents", "skills", "shared-skill", "SKILL.md"),
		"---\nname: shared-skill\ndescription: 共享技能\n---\n")
	writeFixture(t, filepath.Join(ws, ".codebuddy", "skills", "project-codebuddy", "SKILL.md"),
		"no frontmatter\n")
	writeFixture(t, filepath.Join(ws, ".workbuddy", "skills", "project-workbuddy", "SKILL.md"),
		"---\nname: project-workbuddy\n---\n")

	snap := Discover(context.Background(), testOptions(home, ws))
	if !snap.Complete {
		t.Fatal("正常 Skill 目录应使快照完整")
	}

	user := findAsset(t, snap, inventory.AssetSkill, "workbuddy:skill:user-skill")
	if user.Metadata["name"] != "user-skill" {
		t.Fatalf("Skill name = %+v", user.Metadata["name"])
	}
	if user.Metadata["description"] != "用户技能" {
		t.Fatalf("Skill description = %+v", user.Metadata["description"])
	}
	if user.Metadata["allowed_tools_present"] != true {
		t.Fatalf("allowed-tools 未识别: %+v", user.Metadata)
	}
	if user.Metadata["allowed_tools"] != "[Read, Bash]" {
		t.Fatalf("allowed_tools = %+v", user.Metadata["allowed_tools"])
	}
	if user.Metadata["hooks_present"] != true {
		t.Fatalf("hooks 未识别: %+v", user.Metadata)
	}
	if user.Metadata["context"] != "project" {
		t.Fatalf("context = %+v", user.Metadata["context"])
	}
	if user.Metadata["shared_standard"] != false {
		t.Fatalf("用户 Skill 不应标记 shared_standard: %+v", user.Metadata)
	}
	if user.ContentHash == "" || user.ContentState != "pending_upload" {
		t.Fatalf("Skill 内容哈希/状态错误: %+v", user)
	}

	shared := findAsset(t, snap, inventory.AssetSkill, "workbuddy:skill:shared-skill")
	if shared.Metadata["shared_standard"] != true {
		t.Fatalf("共享 Skill 应标记 shared_standard: %+v", shared.Metadata)
	}
	for _, key := range []string{
		"workbuddy:skill:connector-skill",
		"workbuddy:skill:project-codebuddy",
		"workbuddy:skill:project-workbuddy",
	} {
		if _, ok := findAssetOptional(snap, inventory.AssetSkill, key); !ok {
			t.Fatalf("未发现 Skill %s: %+v", key, snap.Assets)
		}
	}
}

func TestSkillFrontmatterInvalidIsNotIncomplete(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy", "skills", "broken-fm", "SKILL.md"),
		"---\nnot: [valid\n---\nbody\n")
	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("非法 frontmatter 不属于发现失败")
	}
	skill := findAsset(t, snap, inventory.AssetSkill, "workbuddy:skill:broken-fm")
	if skill.Metadata["name"] != "broken-fm" {
		t.Fatalf("无有效 name 时应回退到目录名: %+v", skill.Metadata["name"])
	}
}
