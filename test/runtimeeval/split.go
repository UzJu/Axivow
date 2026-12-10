package runtimeeval

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

const (
	// SplitDev is the development partition.
	SplitDev = "dev"
	// SplitHeldOut is the held-out partition. Percentage gates are only applied
	// to full-corpus runs; held-out runs are reported separately.
	SplitHeldOut = "heldout"

	// heldOutModulo controls the fallback hash partition: roughly one in five
	// unlabeled cases is held out.
	heldOutModulo = 5
)

// SplitOf resolves a case's partition. An explicit `split` marker always wins.
// Otherwise the case is partitioned deterministically from a SHA-256 hash of
// its suite (prefixed by source when both are present) so every case produced
// from the same template lands in the same partition and suite templates cannot
// leak across dev and heldout. Cases without suite/source metadata fall back to
// the historical hash of the case ID, so existing corpora keep their splits.
func SplitOf(c Case) string {
	switch strings.ToLower(strings.TrimSpace(c.Split)) {
	case SplitHeldOut:
		return SplitHeldOut
	case SplitDev:
		return SplitDev
	}
	if key := splitGroupKey(c); key != "" {
		return splitForKey(key)
	}
	if c.ID == "" {
		return SplitDev
	}
	return splitForKey(c.ID)
}

// splitGroupKey returns the deterministic grouping key used before the ID
// fallback. Suite is the authoritative grouping unit; Source scopes the suite
// so identically named suites from different benchmarks cannot collide. A case
// with only a Source (no Suite) keeps the ID-hash split: grouping by source
// alone would move an entire benchmark into one partition.
func splitGroupKey(c Case) string {
	suite := strings.ToLower(strings.TrimSpace(c.Suite))
	if suite == "" {
		return ""
	}
	source := strings.ToLower(strings.TrimSpace(c.Source))
	if source != "" {
		return "suite:" + source + "/" + suite
	}
	return "suite:" + suite
}

func splitForKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	if binary.BigEndian.Uint32(sum[:4])%heldOutModulo == 0 {
		return SplitHeldOut
	}
	return SplitDev
}

// IsHeldOut reports whether a case belongs to the held-out partition.
func IsHeldOut(c Case) bool {
	return SplitOf(c) == SplitHeldOut
}

// HeldOut returns only the held-out partition, preserving corpus order.
func HeldOut(cases []Case) []Case {
	return filterSplit(cases, SplitHeldOut)
}

// Dev returns only the development partition, preserving corpus order.
func Dev(cases []Case) []Case {
	return filterSplit(cases, SplitDev)
}

func filterSplit(cases []Case, want string) []Case {
	out := make([]Case, 0, len(cases))
	for _, c := range cases {
		if SplitOf(c) == want {
			out = append(out, c)
		}
	}
	return out
}

// HeldOutFingerprint hashes the held-out partition. It returns an empty string
// when the corpus has no held-out cases, which distinguishes "no held-out set"
// from a hash of an empty set.
func HeldOutFingerprint(cases []Case) string {
	held := HeldOut(cases)
	if len(held) == 0 {
		return ""
	}
	return Fingerprint(held)
}
