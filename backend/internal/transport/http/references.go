package httptransport

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// 跨模块引用目录：表单需要引用已配置资源时，只读取选择所需的标识与展示字段。
// 这些接口与各资源的管理权限分离（references:read），避免为了渲染下拉而授予
// 模型配置、用户管理等更大范围的读取权限。

type modelProfileReference struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Model   string `json:"model"`
	Kind    string `json:"kind"`
	Default bool   `json:"default"`
}

type userReference struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
}

type agentReference struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Product  string `json:"product,omitempty"`
	Hostname string `json:"hostname,omitempty"`
}

type endpointReference struct {
	ID             string                  `json:"id"`
	Hostname       string                  `json:"hostname"`
	Status         string                  `json:"status"`
	InstallationID string                  `json:"installation_id,omitempty"`
	// Owner is the organization-recorded device owner for rendering pickers.
	Owner *inventory.EndpointOwner `json:"owner"`
}

// modelProfileView 返回当前生效的模型配置视图。控制台保存的模型配置由
// modelManager 从 models_file 读取；s.models 只是启动时装配的基线，不能用来
// 判断某个 Profile 现在是否可用。available=false 表示没有可读取的模型服务。
func (s *server) modelProfileView() (modelprovider.ConfigurationView, bool, error) {
	if s.modelManager != nil {
		service, err := s.modelManager.Current()
		if err != nil {
			return modelprovider.ConfigurationView{}, false, err
		}
		return service.View(), true, nil
	}
	if s.models == nil {
		return modelprovider.ConfigurationView{}, false, nil
	}
	return s.models.View(), true, nil
}

func (s *server) handleListModelProfileReferences(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" && kind != "text" && kind != "embedding" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "kind 必须是 text 或 embedding")
		return
	}
	view, available, err := s.modelProfileView()
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "model_config_unavailable", "模型配置不可读取")
		return
	}
	items := make([]modelProfileReference, 0)
	if available {
		for _, profile := range view.Profiles {
			profileKind := profile.Kind
			if profileKind == "" {
				profileKind = "text"
			}
			if kind != "" && profileKind != kind {
				continue
			}
			items = append(items, modelProfileReference{
				ID:      profile.ID,
				Name:    profile.Name,
				Model:   profile.Model,
				Kind:    profileKind,
				Default: profile.ID == view.DefaultProfile,
			})
		}
	}
	writeList(w, items, "")
}

func (s *server) handleListUserReferences(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.identity == nil {
		writeList(w, []userReference{}, "")
		return
	}
	users, next, err := s.identity.ListUsers(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询用户引用失败")
		return
	}
	items := make([]userReference, 0, len(users))
	for _, user := range users {
		items = append(items, userReference{
			ID:          user.ID,
			Username:    user.Username,
			DisplayName: user.DisplayName,
			Role:        user.Role,
			Disabled:    user.Disabled,
		})
	}
	writeList(w, items, next)
}

// handleListAgentReferences 汇总可作为 Agent 标识的两类来源：端点的
// installation_id，以及运行时已上报的 agent_instance_id。
func (s *server) handleListAgentReferences(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	orgID := p.User.OrganizationID
	items := make([]agentReference, 0)
	seen := make(map[string]bool)

	endpoints, err := s.allEndpoints(r.Context(), orgID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点引用失败")
		return
	}
	for _, endpoint := range endpoints {
		if endpoint.InstallationID == "" || seen[endpoint.InstallationID] {
			continue
		}
		seen[endpoint.InstallationID] = true
		items = append(items, agentReference{
			ID:       endpoint.InstallationID,
			Type:     "installation",
			Hostname: endpoint.Hostname,
		})
	}
	if s.runtime != nil {
		tree, err := s.runtime.SessionTree(r.Context(), orgID, 1)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询 Agent 实例失败")
			return
		}
		for _, endpoint := range tree.Endpoints {
			for _, user := range endpoint.Users {
				for _, agent := range user.Agents {
					if agent.AgentInstanceID == "" || seen[agent.AgentInstanceID] {
						continue
					}
					seen[agent.AgentInstanceID] = true
					items = append(items, agentReference{
						ID:       agent.AgentInstanceID,
						Type:     "instance",
						Product:  agent.AgentProduct,
						Hostname: endpoint.Hostname,
					})
				}
			}
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Type != items[j].Type {
			return items[i].Type < items[j].Type
		}
		if items[i].Hostname != items[j].Hostname {
			return items[i].Hostname < items[j].Hostname
		}
		return items[i].ID < items[j].ID
	})
	writeList(w, items, "")
}

func (s *server) handleListEndpointReferences(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	endpoints, err := s.allEndpoints(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询端点引用失败")
		return
	}
	items := make([]endpointReference, 0, len(endpoints))
	for _, endpoint := range endpoints {
		items = append(items, endpointReference{
			ID:             endpoint.ID,
			Hostname:       endpoint.Hostname,
			Status:         string(endpoint.Status),
			InstallationID: endpoint.InstallationID,
			Owner:          endpoint.Owner,
		})
	}
	writeList(w, items, "")
}

// maxReferenceEndpoints 限制引用目录一次返回的端点数量，避免超大组织拖垮
// 选择器；2000 个端点远超单组织常见规模。
const maxReferenceEndpoints = 2000

func (s *server) allEndpoints(ctx context.Context, orgID string) ([]inventory.Endpoint, error) {
	if s.inventory == nil {
		return nil, nil
	}
	var out []inventory.Endpoint
	cursor := ""
	for len(out) < maxReferenceEndpoints {
		page, next, err := s.inventory.ListEndpoints(ctx, orgID, cursor, 200, inventory.EndpointFilter{})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" || len(page) == 0 {
			break
		}
		cursor = next
	}
	if len(out) > maxReferenceEndpoints {
		out = out[:maxReferenceEndpoints]
	}
	return out, nil
}

// agentReferenceSet 返回组织内可作为主体的 Agent 标识。available=false 表示
// 没有可查询的存储（测试或未装配的部署），调用方应跳过校验。
func (s *server) agentReferenceSet(ctx context.Context, orgID string) (map[string]bool, bool, error) {
	set := make(map[string]bool)
	available := false
	endpoints, err := s.allEndpoints(ctx, orgID)
	if err != nil {
		return nil, false, err
	}
	if s.inventory != nil {
		available = true
		for _, endpoint := range endpoints {
			if endpoint.InstallationID != "" {
				set[endpoint.InstallationID] = true
			}
		}
	}
	if s.runtime != nil {
		tree, err := s.runtime.SessionTree(ctx, orgID, 1)
		if err != nil {
			return nil, false, err
		}
		available = true
		for _, endpoint := range tree.Endpoints {
			for _, user := range endpoint.Users {
				for _, agent := range user.Agents {
					if agent.AgentInstanceID != "" {
						set[agent.AgentInstanceID] = true
					}
				}
			}
		}
	}
	return set, available, nil
}

type agentReferenceCheck struct {
	field string
	id    string
}

// requireAgentReferences 校验表单提交的 Agent 标识确实已注册或已上报。
// 返回的 status 为 0 表示通过。
func (s *server) requireAgentReferences(ctx context.Context, orgID string, checks []agentReferenceCheck) (int, string, string) {
	set, available, err := s.agentReferenceSet(ctx, orgID)
	if err != nil {
		return http.StatusInternalServerError, "internal_error", "无法校验 Agent 引用，请稍后重试"
	}
	if !available {
		return 0, "", ""
	}
	for _, check := range checks {
		if check.id == "" {
			continue
		}
		if !set[check.id] {
			return http.StatusBadRequest, "invalid_reference",
				fmt.Sprintf("%s 引用的 Agent 未注册或尚未上报：%s", check.field, check.id)
		}
	}
	return 0, "", ""
}

// requireJudgmentProfileReferences 校验研判设置引用的模型 Profile 存在且类型
// 匹配。没有模型服务时不校验（无法判断），由执行期解析失败兜底；模型配置读取
// 失败且存在非空引用时拒绝保存，避免写入无法验证的引用。
func (s *server) requireJudgmentProfileReferences(item judgment.Settings) (int, string, string) {
	type check struct {
		field string
		id    string
		kind  string
	}
	checks := []check{
		{"profile_id", item.ProfileID, "text"},
		{"sync_profile_id", item.SyncProfileID, "text"},
		{"session_memory.summary.profile_id", item.SessionMemory.Summary.ProfileID, "text"},
		{"detection_plan.embedding_profile", item.DetectionPlan.EmbeddingProfile, "embedding"},
	}
	products := make([]string, 0, len(item.DetectionProductPlans))
	for product := range item.DetectionProductPlans {
		products = append(products, product)
	}
	sort.Strings(products)
	for _, product := range products {
		checks = append(checks, check{
			field: "detection_product_plans." + product + ".embedding_profile",
			id:    item.DetectionProductPlans[product].EmbeddingProfile,
			kind:  "embedding",
		})
	}
	referenced := false
	for _, c := range checks {
		if c.id != "" {
			referenced = true
			break
		}
	}
	if !referenced {
		return 0, "", ""
	}
	view, available, err := s.modelProfileView()
	if err != nil {
		return http.StatusServiceUnavailable, "model_config_unavailable", "模型配置不可读取，无法校验 Profile 引用"
	}
	if !available {
		return 0, "", ""
	}
	kinds := make(map[string]string, len(view.Profiles))
	for _, profile := range view.Profiles {
		kind := profile.Kind
		if kind == "" {
			kind = "text"
		}
		kinds[profile.ID] = kind
	}
	for _, c := range checks {
		if c.id == "" {
			continue
		}
		kind, ok := kinds[c.id]
		if !ok {
			return http.StatusBadRequest, "invalid_reference",
				fmt.Sprintf("%s 引用的模型 Profile 不存在：%s", c.field, c.id)
		}
		if kind != c.kind {
			return http.StatusBadRequest, "invalid_reference",
				fmt.Sprintf("%s 需要 %s 类型的模型 Profile：%s", c.field, c.kind, c.id)
		}
	}
	return 0, "", ""
}
