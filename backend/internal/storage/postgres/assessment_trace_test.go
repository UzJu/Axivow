package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func TestFindingTraceStorageScopeAndEmptyGraph(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "trace-org", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','trace-skill') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1','hash-trace') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRun(ctx, org, version, "trace-request", []string{"static"}); err != nil {
		t.Fatal(err)
	}
	run, err := store.ClaimNextRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	base := assessment.Finding{
		OrganizationID: org, AssessmentRunID: run.ID, AssetID: asset, AssetVersionID: &version,
		ContentHash: "hash-trace", Category: "unsafe.execution", Severity: assessment.SeverityHigh,
		Confidence: 0.9, Detector: "static", DetectorVersion: assessment.StaticDetectorVersion,
		File: "run.py", RuleID: "ast.python.os-system", Quote: "os.system(cmd)", State: assessment.FindingOpen,
	}
	withTrace := base
	line := 3
	withTrace.Line = &line
	withTrace.Trace = assessment.FindingTrace{
		ContentHash: "hash-trace",
		Truncated:   true,
		Nodes: []assessment.TraceNode{
			{ID: "n0", Kind: "source", File: "run.py", Line: 5, Label: "argv"},
			{ID: "n1", Kind: "sink", File: "run.py", Line: 3, Column: 1, Label: "os.system", Severity: "high"},
		},
		Edges: []assessment.TraceEdge{{Source: "n0", Target: "n1", Kind: "flow"}},
	}
	withoutTrace := base
	withoutTrace.RuleID = "ast.python.exec-code"
	withoutTrace.Line = &line
	if err := store.CompleteAssessment(ctx, run, []assessment.Finding{withTrace, withoutTrace}, assessment.RunCompleted, nil); err != nil {
		t.Fatal(err)
	}

	findings, _, err := store.ListFindings(ctx, org, "", 10, assessment.FindingFilter{AssetID: asset})
	if err != nil || len(findings) != 2 {
		t.Fatalf("列表查询失败：%v %+v", err, findings)
	}
	for _, f := range findings {
		if len(f.Trace.Nodes) != 0 || f.Trace.ContentHash != "" {
			t.Fatalf("列表查询不应加载 trace：%+v", f.Trace)
		}
		var id string
		if err := store.pool.QueryRow(ctx, `SELECT id FROM findings WHERE organization_id=$1 AND rule_id=$2`, org, f.RuleID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		trace, err := store.GetFindingTrace(ctx, org, id)
		if err != nil {
			t.Fatal(err)
		}
		switch f.RuleID {
		case "ast.python.os-system":
			if trace.ContentHash != "hash-trace" || !trace.Truncated || len(trace.Nodes) != 2 || len(trace.Edges) != 1 {
				t.Fatalf("trace 读取错误：%+v", trace)
			}
		default:
			// 没有 AST 数据流时按 finding 证据合成“证据 → 判定 → 结论”链路，
			// 仍然绑定当前内容哈希，且不来自旧 trace 数据。
			if trace.ContentHash != "hash-trace" || trace.Origin != assessment.TraceOriginEvidence ||
				trace.Truncated || len(trace.Nodes) != 3 || len(trace.Edges) != 2 || trace.Nodes == nil || trace.Edges == nil {
				t.Fatalf("无 AST trace 的 finding 应返回证据链路：%+v", trace)
			}
			if trace.Nodes[0].Kind != "evidence" || trace.Nodes[1].Kind != "reasoning" || trace.Nodes[2].Kind != "conclusion" {
				t.Fatalf("证据链路节点类型错误：%+v", trace.Nodes)
			}
		}
		if _, err := store.GetFindingTrace(ctx, "00000000-0000-4000-8000-000000000099", id); !errors.Is(err, assessment.ErrNotFound) {
			t.Fatalf("跨组织 trace 应 404：%v", err)
		}
	}
}

func TestFindingTraceIgnoresStaleContentHash(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "trace-stale", "admin")
	var asset, version, runID, findingID string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','stale') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1','new-hash') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash) VALUES($1,$2,'stale') RETURNING id`, org, version).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO findings(organization_id,assessment_run_id,asset_id,content_hash,category,severity,detector,file,rule_id,trace) VALUES($1,$2,$3,'new-hash','unsafe.execution','high','static','run.py','ast.python.os-system',$4) RETURNING id`, org, runID, asset, `{"content_hash":"old-hash","nodes":[{"id":"n0","kind":"sink","file":"run.py","line":1}],"edges":[]}`).Scan(&findingID); err != nil {
		t.Fatal(err)
	}
	trace, err := store.GetFindingTrace(ctx, org, findingID)
	if err != nil {
		t.Fatal(err)
	}
	// 旧 trace 不匹配时不能返回旧图；改为按当前 finding 证据合成链路。
	if trace.ContentHash != "new-hash" || trace.Origin != assessment.TraceOriginEvidence || len(trace.Nodes) != 3 {
		t.Fatalf("内容哈希不匹配时应重建证据链路：%+v", trace)
	}
	for _, node := range trace.Nodes {
		if node.ID == "n0" {
			t.Fatalf("返回了旧内容版本的 trace 节点：%+v", trace)
		}
	}
}
