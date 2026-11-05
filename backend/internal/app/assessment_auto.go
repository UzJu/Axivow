package app

import (
	"log/slog"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// assessmentAutoWiring 汇总自动评估装配所需的策略、模型额度与沙箱修订。
type assessmentAutoWiring struct {
	Policy           assessment.AutoPolicy
	DailyTokenBudget int64
	RequestConfig    assessment.RequestConfig
}

// buildAssessmentAutoWiring 用当前模型视图构造自动评估策略。模型配置不可用
// 时保留配置中的检测器但清空模型字段，使 Sweeper 与入队跳过 AI 检测，绝不
// 回退到静态检测。模型配置通过 models_file 热更新，这里读取启动时的快照；
// 上传触发的自动入队仍会在每次请求时重新解析。
func buildAssessmentAutoWiring(cfg config.Config, models *modelprovider.Manager, logger *slog.Logger) assessmentAutoWiring {
	if logger == nil {
		logger = slog.Default()
	}
	policy := assessment.AutoPolicy{
		Detectors:       append([]string(nil), cfg.AssessmentAuto.Detectors...),
		StaticVersion:   assessment.StaticDetectorVersion,
		SemanticVersion: assessment.SemanticDetectorVersion,
		PromptVersion:   assessment.SemanticPromptVersion,
	}
	wiring := assessmentAutoWiring{Policy: policy}
	if policy.Has("ai") {
		service, err := models.Current()
		if err != nil || service == nil {
			logger.Warn("模型配置不可用，自动评估将跳过 AI 检测", "error", err)
		} else {
			view := service.View()
			profileID := cfg.AssessmentAuto.ModelProfile
			if profileID == "" {
				profileID = view.DefaultProfile
			}
			profile, err := service.ResolveProfile(profileID)
			if err != nil {
				logger.Warn("自动评估模型 Profile 不可用，AI 自动任务将跳过", "profile", profileID, "error", err)
			} else {
				wiring.Policy.ModelDigest = view.ConfigurationHash
				wiring.Policy.ModelRevision = view.Revision
				wiring.Policy.ModelProfile = profile.ID
				wiring.DailyTokenBudget = profile.DailyTokenBudget
			}
		}
	}
	// 沙箱策略修订在创建 run 时绑定，Worker 不依赖部署配置是否变更。
	wiring.RequestConfig = assessment.RequestConfig{
		SandboxPolicyRevision: sandbox.PolicyRevision(cfg.Sandbox.EffectiveEvalRevision()),
	}
	return wiring
}

// skillAssessmentDefaults 把 YAML 部署默认值映射为组织未保存设置时使用的
// 平台评估开关；组织保存后以数据库为准。
func skillAssessmentDefaults(cfg config.Config) assessment.SkillAssessmentSettings {
	return assessment.SkillAssessmentSettings{
		AutoEnabled:        cfg.AssessmentAuto.Enabled,
		SandboxEnabled:     cfg.AssessmentAuto.Sandbox.Enabled,
		SandboxTrigger:     cfg.AssessmentAuto.Sandbox.Trigger,
		SandboxMinSeverity: assessment.Severity(cfg.AssessmentAuto.Sandbox.MinSeverity),
		Source:             "yaml",
	}
}
