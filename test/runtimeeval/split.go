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
// Cases without a marker are partitioned deterministically from a SHA-256 hash
// of the case ID, so the same corpus produces the same split on every run.
func SplitOf(c Case) string {
	switch strings.ToLower(strings.TrimSpace(c.Split)) {
	case SplitHeldOut:
		return SplitHeldOut
	case SplitDev:
		return SplitDev
	}
	if c.ID == "" {
		return SplitDev
	}
	sum := sha256.Sum256([]byte(c.ID))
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
