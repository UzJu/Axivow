// Package probefactory returns the OS probe for the current build target so
// packages outside agent/internal/app (runtime, adapters) can enumerate
// processes without each owning a platform switch.
//
// New returns nil on platforms without a probe implementation. Callers must
// handle nil by skipping the OS-level work instead of failing outright.
package probefactory
