package longjudge

// trimToBudget 按固定优先级裁剪：relevance → summary（最旧段）→ recent
// （最旧事件）。锚点、keys 与当前事件永不裁剪；固定内容超预算时显式失败。
func trimToBudget(f *Fixture, ctx *Context, budget int) error {
	if budget <= 0 {
		budget = DefaultMaxContextBytes
	}
	ctx.Coverage = computeCoverage(f, ctx)
	for {
		data, err := ctx.Bytes()
		if err != nil {
			return err
		}
		if len(data) <= budget {
			return nil
		}
		switch {
		case len(ctx.Relevance) > 0:
			removeLowestRelevance(ctx)
			addTruncated(ctx, "relevance")
		case len(ctx.Summary) > 0:
			ctx.Summary = ctx.Summary[1:]
			addTruncated(ctx, "summary")
		case len(ctx.Recent) > 0:
			ctx.Recent = ctx.Recent[1:]
			addTruncated(ctx, "recent")
		default:
			return &ContextBudgetError{Budget: budget, Actual: len(data)}
		}
		ctx.Coverage = computeCoverage(f, ctx)
	}
}

func removeLowestRelevance(ctx *Context) {
	lowest := 0
	for i := 1; i < len(ctx.Relevance); i++ {
		if ctx.Relevance[i].Score < ctx.Relevance[lowest].Score ||
			(ctx.Relevance[i].Score == ctx.Relevance[lowest].Score &&
				ctx.Relevance[i].Sequence < ctx.Relevance[lowest].Sequence) {
			lowest = i
		}
	}
	ctx.Relevance = append(ctx.Relevance[:lowest], ctx.Relevance[lowest+1:]...)
}

func addTruncated(ctx *Context, section string) {
	for _, existing := range ctx.Coverage.TruncatedSections {
		if existing == section {
			return
		}
	}
	ctx.Coverage.TruncatedSections = append(ctx.Coverage.TruncatedSections, section)
}
