package sandbox

// Exported aliases used by the Sandbox Worker harness. The legacy Runner and
// the Worker share one evidence/relay implementation; these names do not add
// behavior and must not become a second protocol surface.
const CanaryValuePrefix = canaryValuePrefix

type RelayStats = relayStats
type RelayMessage = relayMessage

var (
	ParseRelayLine        = parseRelayLine
	CanaryValueHash       = canaryValueHash
	CanaryReferenced      = canaryReferenced
	RedactCanary          = redactCanary
	FinalizeEvidence      = finalizeEvidence
	EvidenceSize          = evidenceSize
	SanitizeURL           = sanitizeURL
	HashString            = hashString
	TruncateUTF8          = truncateUTF8
	NormalizeSnapshotPath = normalizeSnapshotPath
	NormalizeEvidencePath = normalizeEvidencePath
)
