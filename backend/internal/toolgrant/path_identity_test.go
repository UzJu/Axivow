package toolgrant

import (
	"context"
	"errors"
	"testing"
)

// S3：路径身份与目录边界。Backend 只比较 Agent 已按目标操作系统解析完成的
// 绝对路径，不使用 Backend 主机规则解释请求路径。

func TestAuthorizePathTraversalAndPrefixCollision(t *testing.T) {
	cases := []struct {
		name     string
		scope    ResourceScope
		resource Resource
		want     DecisionEffect
		reason   string
	}{
		{
			name:     "目录内路径允许",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/a"}},
			want:     DecisionAllow,
		},
		{
			name:     "穿越段直接拒绝",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/../secret/key"}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "前缀碰撞不能命中",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project-other/a"}},
			want:     DecisionDeny,
			reason:   ReasonScopeMismatch,
		},
		{
			name:     "目录本身也被目录范围覆盖",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project"}},
			want:     DecisionAllow,
		},
		{
			name:     "精确路径只匹配同一表示",
			scope:    ResourceScope{Paths: []string{"/work/project/secret.txt"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/secret.txt.bak"}},
			want:     DecisionDeny,
			reason:   ReasonScopeMismatch,
		},
		{
			name:     "POSIX 反斜线不按 Windows 分隔符解释",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{`/work\project\secret`}},
			want:     DecisionDeny,
			reason:   ReasonScopeMismatch,
		},
		{
			name:     "残留点段直接拒绝",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/./a"}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "重复分隔符直接拒绝",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project//a"}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "通配路径直接拒绝",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/*"}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := testService(newFakeStore())
			mustCreate(t, svc, scopeInput(tc.scope))
			decision := authorize(t, svc, AuthorizeRequest{
				ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
				Resource: tc.resource,
			})
			if decision.Effect != tc.want {
				t.Fatalf("decision = %#v，期望 %s", decision, tc.want)
			}
			if tc.reason != "" && decision.ReasonCode != tc.reason {
				t.Fatalf("reason = %q，期望 %q", decision.ReasonCode, tc.reason)
			}
		})
	}
}

// 旧 Agent 没有解析状态、或没有平台信息时，带路径范围的 grant 一律不命中；
// 不能回退原始字符串前缀比较，也不影响无路径维度的 grant。
func TestAuthorizePathScopedRequiresResolvedEvidence(t *testing.T) {
	cases := []struct {
		name     string
		resource Resource
		reason   string
	}{
		{
			name:     "旧 Agent 无解析状态",
			resource: Resource{Paths: []string{"/work/project/a"}},
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "声明未解析",
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionUnresolved, Paths: []string{"/work/project/a"}},
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "未声明平台风格",
			resource: Resource{PathResolution: PathResolutionResolved, Paths: []string{"/work/project/a"}},
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "风格与授权范围冲突",
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`C:\work\project\a`}},
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "请求缺失路径维度",
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved},
			reason:   ReasonScopeMismatch,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := testService(newFakeStore())
			mustCreate(t, svc, scopeInput(ResourceScope{Paths: []string{"/work/project/"}}))
			decision := authorize(t, svc, AuthorizeRequest{
				ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
				Resource: tc.resource,
			})
			if decision.Effect != DecisionDeny || decision.ReasonCode != tc.reason {
				t.Fatalf("decision = %#v，期望 deny %s", decision, tc.reason)
			}
		})
	}

	// 无路径维度的 grant 不受路径证据影响。
	t.Run("无路径维度不受影响", func(t *testing.T) {
		svc := testService(newFakeStore())
		mustCreate(t, svc, scopeInput(ResourceScope{Hosts: []string{"api.company.test"}}))
		decision := authorize(t, svc, AuthorizeRequest{
			ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
			Resource: Resource{Paths: []string{"/work/project/a"}, Hosts: []string{"api.company.test"}},
		})
		if decision.Effect != DecisionAllow {
			t.Fatalf("host-only grant 不应被路径证据缺失否决: %#v", decision)
		}
	})
}

// 多个路径中只要有一项不可信，整次路径解析即不可用；不能用另一项已解析的
// 路径完成放行。
func TestAuthorizePathUnresolvedInAnyItemDenies(t *testing.T) {
	svc := testService(newFakeStore())
	mustCreate(t, svc, scopeInput(ResourceScope{Paths: []string{"/work/project/"}}))
	decision := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
		Resource: Resource{
			PathStyle:      PathStylePosix,
			PathResolution: PathResolutionResolved,
			Paths:          []string{"/work/project/a", "/work/project/../secret"},
		},
	})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonPathIdentityUnverified {
		t.Fatalf("混合路径不得放行: %#v", decision)
	}
}

func TestAuthorizeWindowsPathForms(t *testing.T) {
	cases := []struct {
		name     string
		scope    ResourceScope
		resource Resource
		want     DecisionEffect
		reason   string
	}{
		{
			name:     "盘符目录范围命中",
			scope:    ResourceScope{Paths: []string{`C:\work\project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`C:\work\project\a.txt`}},
			want:     DecisionAllow,
		},
		{
			name:     "正斜线输入按 Windows 分隔符规范化后比较",
			scope:    ResourceScope{Paths: []string{`C:\work\project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`C:/work/project/a.txt`}},
			want:     DecisionAllow,
		},
		{
			name:     "保留大小写保守比较",
			scope:    ResourceScope{Paths: []string{`C:\Work\Project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`C:\work\project\a.txt`}},
			want:     DecisionDeny,
			reason:   ReasonScopeMismatch,
		},
		{
			name:     "前缀碰撞不能命中",
			scope:    ResourceScope{Paths: []string{`C:\work\project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`C:\work\project-other\a.txt`}},
			want:     DecisionDeny,
			reason:   ReasonScopeMismatch,
		},
		{
			name:     "UNC 范围命中",
			scope:    ResourceScope{Paths: []string{`\\server\share\work\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`\\server\share\work\a.txt`}},
			want:     DecisionAllow,
		},
		{
			name:     "盘符相对路径直接拒绝",
			scope:    ResourceScope{Paths: []string{`C:\work\project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`C:work\project\a.txt`}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "设备命名空间直接拒绝",
			scope:    ResourceScope{Paths: []string{`C:\work\project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`\\?\C:\work\project\a.txt`}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "设备路径直接拒绝",
			scope:    ResourceScope{Paths: []string{`C:\work\project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`\\.\PhysicalDrive0`}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "穿越段直接拒绝",
			scope:    ResourceScope{Paths: []string{`C:\work\project\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`C:\work\project\..\secret\k.txt`}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "UNC 根相对路径直接拒绝",
			scope:    ResourceScope{Paths: []string{`\\server\share\work\`}},
			resource: Resource{PathStyle: PathStyleWindows, PathResolution: PathResolutionResolved, Paths: []string{`\work\a.txt`}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := testService(newFakeStore())
			mustCreate(t, svc, scopeInput(tc.scope))
			decision := authorize(t, svc, AuthorizeRequest{
				ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
				Resource: tc.resource,
			})
			if decision.Effect != tc.want {
				t.Fatalf("decision = %#v，期望 %s", decision, tc.want)
			}
			if tc.reason != "" && decision.ReasonCode != tc.reason {
				t.Fatalf("reason = %q，期望 %q", decision.ReasonCode, tc.reason)
			}
		})
	}
}

// 授权范围本身必须是明确的绝对路径：相对、穿越、通配、设备命名空间与风格
// 混用都在创建时拒绝，不静默扩大范围。
func TestCreateRejectsAmbiguousScopePaths(t *testing.T) {
	svc := testService(newFakeStore())
	for _, paths := range [][]string{
		{"relative/path"},
		{"./work"},
		{"/work/../etc"},
		{"/work/*"},
		{`C:\work`, "/posix/path"},
		{`\\?\C:\work`},
		{`C:relative`},
		{`\rootonly`},
	} {
		if _, err := svc.Create(context.Background(), testOrg, "admin", CreateInput{
			Principal:      agentPrincipal(),
			Product:        "claude-code",
			ToolPattern:    "mcp__filesystem__read",
			AllowedActions: []Action{ActionRead},
			ResourceScope:  ResourceScope{Paths: paths},
		}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("路径 %v err = %v，期望 ErrInvalidInput", paths, err)
		}
	}
	// 合法的 POSIX/Windows 绝对范围仍可创建，并记录推断后的风格。
	posix := mustCreate(t, svc, scopeInput(ResourceScope{Paths: []string{"/work/project/"}}))
	if posix.ResourceScope.PathStyle != PathStylePosix {
		t.Fatalf("path_style = %q，期望 posix", posix.ResourceScope.PathStyle)
	}
	windows := mustCreate(t, svc, scopeInput(ResourceScope{Paths: []string{`C:\work\project\`}}))
	if windows.ResourceScope.PathStyle != PathStyleWindows {
		t.Fatalf("path_style = %q，期望 windows", windows.ResourceScope.PathStyle)
	}
}
