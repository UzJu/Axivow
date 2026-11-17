package detection

// projectFactsForModel 返回“允许发给模型”的事实副本。它是正文外发的唯一
// 投影点：analyzer 包、反事实验证与元数据 Critic 都只能用它的输出。
//
// 投影只清除正文与参数值，保留标识、完整性等级、路径/主机等结构信息；
// 这样 coverage 仍能描述“有哪些事实”，而“正文是否发送”由配置决定。
func projectFactsForModel(facts []Fact, cfg AnalyzerConfig) []Fact {
	out := make([]Fact, len(facts))
	copy(out, facts)
	for i := range out {
		fact := &out[i]
		if !cfg.AllowPrompt && fact.Kind == FactPrompt {
			fact.Data.Excerpt = ""
		}
		if !cfg.AllowToolResult && (fact.Kind == FactToolResult || fact.Kind == FactContext) {
			fact.Data.Excerpt = ""
		}
		if !cfg.AllowToolInput {
			fact.Tool.Input = nil
		}
	}
	return out
}
