package detection

// FindingFilter narrows a findings listing by session, family, verdict,
// status, coverage state, experiment/arm and agent product. Empty fields do
// not filter. Query is a case-insensitive substring search over detection
// name, summary, family code and family display label. AgentProduct matches
// the owning agent session, because a finding row itself is product-neutral.
type FindingFilter struct {
	SessionID     string
	Family        string
	Verdict       string
	Status        string
	CoverageState string
	Query         string
	ExperimentID  string
	Arm           string
	AgentProduct  string
	Limit         int
	Offset        int
}

// FindingPage is one offset-paginated page of findings. HasMore reports that
// at least one further row exists beyond this page.
type FindingPage struct {
	Items   []Finding
	Limit   int
	Offset  int
	HasMore bool
}
