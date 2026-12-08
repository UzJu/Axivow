package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestDiscoverSkillsFollowsSymlinkAndPreventsCycles(t *testing.T) {
	home := t.TempDir()
	external := t.TempDir()
	targetSkill := filepath.Join(external, "linked-skill")
	writeFixture(t, filepath.Join(targetSkill, "SKILL.md"), "# Linked Skill\n")
	writeFixture(t, filepath.Join(targetSkill, "helper.txt"), "ok\n")

	skillsRoot := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(skillsRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(skillsRoot, "linked-skill")
	if err := os.Symlink(targetSkill, linkPath); err != nil {
		if runtime.GOOS == "windows" {
			// Fallback to Windows Directory Junction when unprivileged symlink creation is disabled.
			if out, jErr := exec.Command("cmd", "/c", "mklink", "/J", linkPath, targetSkill).CombinedOutput(); jErr != nil {
				t.Skipf("symlink and junction both unavailable: %v (%s)", jErr, string(out))
			}
		} else {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	// Cycle: skillsRoot/loop -> skillsRoot
	loopPath := filepath.Join(skillsRoot, "loop")
	if err := os.Symlink(skillsRoot, loopPath); err != nil && runtime.GOOS == "windows" {
		_ = exec.Command("cmd", "/c", "mklink", "/J", loopPath, skillsRoot).Run()
	}

	snap := Discover(context.Background(), testOptions(home))
	skills := findAssets(snap, inventory.AssetSkill)
	var found *inventory.Asset
	for i := range skills {
		if skills[i].Metadata["name"] == "linked-skill" {
			found = &skills[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected symlink/junction skill to be discovered, got %d skills", len(skills))
	}
	if found.ContentState != "pending_upload" || found.ContentHash == "" {
		t.Fatalf("unexpected content state=%q hash=%q", found.ContentState, found.ContentHash)
	}
	if count, _ := found.Metadata["manifest_file_count"].(int); count < 2 {
		t.Fatalf("expected manifest_file_count >= 2, got %v", found.Metadata["manifest_file_count"])
	}

	archive, err := inventory.ArchiveSkill(filepath.Dir(found.SourcePath))
	if err != nil {
		t.Fatalf("ArchiveSkill on symlink/junction dir failed: %v", err)
	}
	if len(archive.Archive) == 0 || archive.SHA256 == "" {
		t.Fatal("expected non-empty skill archive from symlink/junction dir")
	}
}

func TestSafeSkillWalkTargetRejectsExcludedAndRoot(t *testing.T) {
	excluder := platform.NewPathExcluder()
	if isSafeSkillWalkTarget(string(filepath.Separator), excluder) {
		t.Fatal("root path must be rejected")
	}
	if runtime.GOOS == "windows" {
		if isSafeSkillWalkTarget(`C:\Windows\System32\config`, excluder) {
			t.Fatal("excluded Windows system path must be rejected")
		}
	} else {
		if isSafeSkillWalkTarget("/proc", excluder) {
			t.Fatal("excluded /proc path must be rejected")
		}
	}
}
