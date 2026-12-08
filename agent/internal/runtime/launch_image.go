package runtime

import "time"

// LaunchImage is independent of the product version observed in a hook.
type LaunchImage struct {
	InstanceID  string    `json:"instance_id"`
	Path        string    `json:"path"`
	Source      string    `json:"source"`
	ObservedAt  time.Time `json:"observed_at"`
	ReleaseHint string    `json:"release_hint,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
	Size        int64     `json:"size,omitempty"`
}
