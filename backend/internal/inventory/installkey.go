package inventory

import "time"

// InstallKey is the organization's reusable endpoint installation credential.
// The full key is stored encrypted for display; enrollment looks it up by hash.
type InstallKey struct {
	ID             string
	OrganizationID string
	// DepartmentID 为空表示组织级安装密钥；非空表示只把设备注册到该部门。
	DepartmentID     *string
	Name             string
	Prefix           string
	SecretCiphertext string
	CreatedBy        string
	CreatedAt        time.Time
	LastUsedAt       *time.Time
	RevokedAt        *time.Time
}
