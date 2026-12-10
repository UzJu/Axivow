package helper

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

// stableCanaryBucket maps a stable identity (native session ID, product
// instance ID or event ID) to a 0-99 bucket using the same construction as the
// backend rollout (detection.StableBucket): sha256(identity), first 8 bytes as
// a big-endian uint64, modulo 100.
//
// The identity must not change between events of one session. Payload hashes
// are deliberately not used here: bucketing each request's payload moved a
// session between canary arms on every event, so its judgments were not
// comparable and the canary described events rather than sessions.
func stableCanaryBucket(identity string) int {
	sum := sha256.Sum256([]byte(identity))
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

// canaryAllows reports whether a sync judgment may run for identity under a
// CanaryPercent. 0 and 100 both mean "all events" (the existing policy and
// console semantics: 0 or 100 = 全量), and 1..99 is a stable per-session
// canary. Callers must not turn an identity-less request into a per-event
// coin flip; canaryIdentity always returns a non-empty identity.
func canaryAllows(percent int, identity string) bool {
	if percent <= 0 || percent >= 100 {
		return true
	}
	return stableCanaryBucket(identity) < percent
}

// canaryIdentity picks the most stable identity available for canary
// bucketing: the native session first, then the product install/endpoint
// (instance ID), then the observation event, and finally the payload hash as a
// last resort for identity-less clients. The prefixes keep the domains
// distinct so a session ID cannot collide with an instance or event ID.
func canaryIdentity(sessionID, instanceID, eventID, payloadHash string) string {
	switch {
	case strings.TrimSpace(sessionID) != "":
		return "session\x00" + sessionID
	case strings.TrimSpace(instanceID) != "":
		return "instance\x00" + instanceID
	case strings.TrimSpace(eventID) != "":
		return "event\x00" + eventID
	default:
		return "payload\x00" + payloadHash
	}
}
