package sandbox

// DefaultEvalRevision is used when sandbox.eval_revision is empty. It is part
// of policy revision derivation, not an execution fallback.
const DefaultEvalRevision = "1"

func EvalRevisionValue(revision string) string {
	if revision == "" {
		return DefaultEvalRevision
	}
	return revision
}
