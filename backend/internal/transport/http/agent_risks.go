package httptransport

import (
	"context"
	"net/http"
	"time"
)

const (
	// agentSessionRiskWindow 限制 Agent 拉取的会话必须最近有事件，避免把早已
	// 结束的历史会话风险长期缓存在端点上。
	agentSessionRiskWindow = 24 * time.Hour
	// agentSessionRiskLimit 限制单次下发的会话数，Agent 侧缓存大小有界。
	agentSessionRiskLimit = 200
)

// agentSessionRiskRow 与 postgres 存储实现共享同一个匿名结构体形状，因此
// transport 不需要导入具体存储适配包；测试中的编译期断言保证两侧不漂移。
type agentSessionRiskRow = struct {
	NativeSessionID string
	RiskScore       int
	Verdict         string
	ControlPoint    string
	RuleID          string
	AlertID         string
	UpdatedAt       time.Time
}

// agentSessionRiskStore 是 Agent 会话风险读取端口，由 runtime.Store 的具体
// 实现按需提供。
type agentSessionRiskStore interface {
	ListEndpointSessionRisks(ctx context.Context, orgID, endpointID string, since time.Time, limit int) ([]agentSessionRiskRow, error)
}

type agentSessionRisk struct {
	NativeSessionID string    `json:"native_session_id"`
	RiskScore       int       `json:"risk_score"`
	Verdict         string    `json:"verdict"`
	ControlPoint    string    `json:"control_point"`
	RuleID          string    `json:"rule_id"`
	AlertID         string    `json:"alert_id,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type agentSessionRisksResponse struct {
	Sessions []agentSessionRisk `json:"sessions"`
}

// handleAgentSessionRisks 让 Agent daemon 低频拉取本端点最近的会话风险，供
// 同步拦截在模型不可用时使用。认证与作用域完全来自安装实例的 Bearer 令牌：
// 只返回该 installation 所属 org/endpoint 的数据，不接受任何客户端传入的
// 组织或端点参数。
func (s *server) handleAgentSessionRisks(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.agentInstallation(r)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "agent_token_invalid", "Agent 令牌无效或已撤销")
		return
	}
	store, ok := s.runtime.(agentSessionRiskStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "session_risks_unavailable", "会话风险服务未启用")
		return
	}
	rows, err := store.ListEndpointSessionRisks(
		r.Context(), inst.OrganizationID, inst.EndpointID,
		time.Now().UTC().Add(-agentSessionRiskWindow), agentSessionRiskLimit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话风险失败")
		return
	}
	resp := agentSessionRisksResponse{Sessions: make([]agentSessionRisk, 0, len(rows))}
	for _, row := range rows {
		resp.Sessions = append(resp.Sessions, agentSessionRisk{
			NativeSessionID: row.NativeSessionID,
			RiskScore:       row.RiskScore,
			Verdict:         row.Verdict,
			ControlPoint:    row.ControlPoint,
			RuleID:          row.RuleID,
			AlertID:         row.AlertID,
			UpdatedAt:       row.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, resp)
}
