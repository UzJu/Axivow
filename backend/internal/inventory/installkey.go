package inventory

import "time"

// InstallKey is the organization's reusable endpoint installation credential.
// The full key is stored encrypted for display; enrollment looks it up by hash.
type InstallKey struct {
	ID               string
	OrganizationID   string
	Name             string
	Prefix           string
	SecretCiphertext string
	CreatedBy        string
	CreatedAt        time.Time
	LastUsedAt       *time.Time
	RevokedAt        *time.Time
}
