package httptransport

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeInstallKeyStore struct {
	secret     []byte
	badCipher  bool
	lastDept   *string
	lastRotate *string
	lastRevoke *string
}

func (f *fakeInstallKeyStore) GetActiveInstallKey(_ context.Context, _ string, dept *string) (inventory.InstallKey, error) {
	if !f.badCipher {
		return inventory.InstallKey{}, inventory.ErrNotFound
	}
	// 12 字节随机段 + 空密文：结构合法但无法通过 GCM 校验，模拟封装密钥变更后
	// 的既有密钥行。
	garbage := base64.StdEncoding.EncodeToString(make([]byte, 28))
	return inventory.InstallKey{ID: "k0", Prefix: "deadbeef", DepartmentID: dept, SecretCiphertext: garbage, CreatedAt: time.Now()}, nil
}

func (f *fakeInstallKeyStore) EnsureInstallKey(_ context.Context, orgID string, dept *string, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error) {
	f.lastDept = dept
	// ensureInstallKey 会在返回后解密 SecretCiphertext，假存储必须返回可解密的密文。
	sealed, _ := identity.EncryptInstallKey(f.secret, "axik_"+prefix+"_secret")
	return inventory.InstallKey{ID: "k1", OrganizationID: orgID, Name: name, Prefix: prefix, DepartmentID: dept, SecretCiphertext: sealed, CreatedAt: time.Now()}, nil
}

func (f *fakeInstallKeyStore) RotateInstallKey(_ context.Context, orgID string, dept *string, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error) {
	f.lastRotate = dept
	return inventory.InstallKey{ID: "k2", OrganizationID: orgID, Name: name, Prefix: prefix, DepartmentID: dept, CreatedAt: time.Now()}, nil
}

func (f *fakeInstallKeyStore) RevokeInstallKey(_ context.Context, _ string, dept *string) error {
	f.lastRevoke = dept
	return nil
}

// installKeyInventory 只实现部门校验；其他 inventory.Store 方法由嵌入的 nil 接口兜底。
type installKeyInventory struct {
	inventory.Store
	err error
}

func (f *installKeyInventory) GetEndpointGroup(_ context.Context, orgID, groupID string) (inventory.EndpointGroup, error) {
	if f.err != nil {
		return inventory.EndpointGroup{}, f.err
	}
	return inventory.EndpointGroup{ID: groupID, OrganizationID: orgID, Name: "研发部"}, nil
}

func installKeyRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
}

func TestInstallSettingsScopedByDepartment(t *testing.T) {
	secret := make([]byte, 32)
	store := &fakeInstallKeyStore{secret: secret}
	s := &server{inventory: &installKeyInventory{}, installKeys: store, installKeySecret: secret}
	rec := httptest.NewRecorder()
	s.handleGetInstallSettings(rec, installKeyRequest(http.MethodGet, "/api/v1/install-settings?department_id=g-1", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.lastDept == nil || *store.lastDept != "g-1" {
		t.Fatalf("应按部门获取密钥: %v", store.lastDept)
	}
	if !strings.Contains(rec.Body.String(), `"department_name":"研发部"`) {
		t.Fatalf("响应应包含部门名称: %s", rec.Body.String())
	}
}

// 封装密钥变更后，既有密钥行再也无法解密。读取安装设置必须为该范围重新
// 签发密钥，而不是把控制台卡在 500 上。
func TestInstallSettingsReissuesUndecryptableKey(t *testing.T) {
	secret := make([]byte, 32)
	store := &fakeInstallKeyStore{secret: secret, badCipher: true}
	s := &server{inventory: &installKeyInventory{}, installKeys: store, installKeySecret: secret,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.handleGetInstallSettings(rec, installKeyRequest(http.MethodGet, "/api/v1/install-settings?department_id=g-1", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.lastRotate == nil || *store.lastRotate != "g-1" {
		t.Fatalf("应在该部门重新签发密钥: %v", store.lastRotate)
	}
	if !strings.Contains(rec.Body.String(), `"key":"axik_`) {
		t.Fatalf("响应应返回新密钥: %s", rec.Body.String())
	}
}

func TestInstallSettingsRejectsUnknownDepartment(t *testing.T) {
	secret := make([]byte, 32)
	inv := &installKeyInventory{err: inventory.ErrNotFound}
	s := &server{inventory: inv, installKeys: &fakeInstallKeyStore{secret: secret}, installKeySecret: secret}
	rec := httptest.NewRecorder()
	s.handleGetInstallSettings(rec, installKeyRequest(http.MethodGet, "/api/v1/install-settings?department_id=missing", ""))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_department") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRotateInstallKeyScopedByDepartment(t *testing.T) {
	secret := make([]byte, 32)
	store := &fakeInstallKeyStore{secret: secret}
	s := &server{inventory: &installKeyInventory{}, installKeys: store, installKeySecret: secret}
	rec := httptest.NewRecorder()
	s.handleRotateInstallKey(rec, installKeyRequest(http.MethodPost, "/api/v1/install-keys/rotate", `{"department_id":"g-1"}`))
	if rec.Code != http.StatusOK || store.lastRotate == nil || *store.lastRotate != "g-1" {
		t.Fatalf("status=%d dept=%v body=%s", rec.Code, store.lastRotate, rec.Body.String())
	}
}

func TestRevokeInstallKeyScopedByDepartment(t *testing.T) {
	secret := make([]byte, 32)
	store := &fakeInstallKeyStore{secret: secret}
	s := &server{inventory: &installKeyInventory{}, installKeys: store, installKeySecret: secret}
	rec := httptest.NewRecorder()
	s.handleRevokeInstallKey(rec, installKeyRequest(http.MethodPost, "/api/v1/install-keys/revoke", `{"department_id":"g-1"}`))
	if rec.Code != http.StatusNoContent || store.lastRevoke == nil || *store.lastRevoke != "g-1" {
		t.Fatalf("status=%d dept=%v body=%s", rec.Code, store.lastRevoke, rec.Body.String())
	}
}
