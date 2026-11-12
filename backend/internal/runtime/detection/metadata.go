package detection

// LabelOption is a backend-owned enum value and its display label. The console
// renders these labels instead of hardcoding detection semantics.
type LabelOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Metadata describes the stable detection enums used by filters and findings.
// It is returned with finding pages so the console never has to guess labels or
// duplicate the family catalog.
type Metadata struct {
	Families       []LabelOption `json:"families"`
	Verdicts       []LabelOption `json:"verdicts"`
	Statuses       []LabelOption `json:"statuses"`
	CoverageStates []LabelOption `json:"coverage_states"`
}

// Catalog returns the backend-owned detection enum catalog.
func Catalog() Metadata {
	families := make([]LabelOption, 0, len(Families))
	for _, family := range Families {
		families = append(families, LabelOption{
			Value: string(family),
			Label: FamilyLabel(family),
		})
	}
	return Metadata{
		Families: families,
		Verdicts: []LabelOption{
			{Value: string(VerdictMalicious), Label: "恶意"},
			{Value: string(VerdictSuspicious), Label: "可疑"},
			{Value: string(VerdictBenign), Label: "未见风险"},
			{Value: string(VerdictUndetermined), Label: "无法确定"},
		},
		Statuses: []LabelOption{
			{Value: string(StatusOpen), Label: "待复核"},
			{Value: string(StatusNeedsReview), Label: "需人工复核"},
			{Value: string(StatusConfirmed), Label: "已确认"},
			{Value: string(StatusFalsePositive), Label: "误报"},
			{Value: string(StatusInsufficientContext), Label: "覆盖不足"},
			{Value: string(StatusConflict), Label: "结论冲突"},
		},
		CoverageStates: []LabelOption{
			{Value: CoverageComplete, Label: "完整"},
			{Value: CoveragePartial, Label: "部分缺失"},
			{Value: CoverageNotCollected, Label: "未采集"},
			{Value: CoverageNotSupported, Label: "产品不支持"},
		},
	}
}
