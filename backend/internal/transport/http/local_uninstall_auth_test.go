package httptransport

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
	"github.com/UzJu/Axivow/internal/uninstallauth"
)

type uninstallAuthInventory struct{ inventory.Store }

func (uninstallAuthInventory) GetAgentInstallationByToken(_ context.Context, hash string) (inventory.AgentInstallation, error) {
	endpoint, installation := "endpoint-one", "install-one"
	if hash == uninstallauth.TokenHash("fixture-other-token") {
		endpoint, installation = "endpoint-two", "install-two"
	}
	if hash != uninstallauth.TokenHash("fixture-agent-token") && hash != uninstallauth.TokenHash("fixture-other-token") {
		return inventory.AgentInstallation{}, inventory.ErrNotFound
	}
	return inventory.AgentInstallation{EndpointID: endpoint, InstallationID: installation, OrganizationID: "org-one"}, nil
}

type uninstallAuthUsers struct {
	identity.Store
	user identity.User
}

func (s *uninstallAuthUsers) GetUserByUsername(_ context.Context, org, name string) (identity.User, error) {
	if org != s.user.OrganizationID || name != s.user.Username {
		return identity.User{}, identity.ErrNotFound
	}
	return s.user, nil
}

func TestLocalUninstallAuthorizationHTTP(t *testing.T) {
	hash, err := identity.HashPassword("fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	users := &uninstallAuthUsers{user: identity.User{Username: "fixture-admin", OrganizationID: "org-one", Role: identity.RolePlatformAdmin, PasswordHash: hash}}
	signer, _, err := identity.LoadOrCreatePolicySigner(filepath.Join(t.TempDir(), "policy.pem"))
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(Options{Identity: users, Inventory: uninstallAuthInventory{}, PolicySigner: signer, LoginMaxFailures: 20, LoginFailureWindow: time.Minute, LoginLockDuration: time.Minute})
	valid := uninstallauth.Request{Target: uninstallauth.Target{Organization: "org-one", Installation: "install-one", TokenHash: uninstallauth.TokenHash("fixture-agent-token"), Operation: "purge", Nonce: strings.Repeat("01", 32)}, Username: users.user.Username, Password: "fixture-password"}
	for _, tc := range []struct {
		name, token, role string
		edit              func(*uninstallauth.Request)
		allow             bool
	}{
		{"authorized", "fixture-agent-token", identity.RolePlatformAdmin, nil, true},
		{"missing password", "fixture-agent-token", identity.RolePlatformAdmin, func(r *uninstallauth.Request) { r.Password = "" }, false},
		{"wrong password", "fixture-agent-token", identity.RolePlatformAdmin, func(r *uninstallauth.Request) { r.Password = "arbitrary" }, false},
		{"viewer password", "fixture-agent-token", identity.RoleViewer, nil, false},
		{"other org", "fixture-agent-token", identity.RolePlatformAdmin, func(r *uninstallauth.Request) { r.Organization = "org-two" }, false},
		{"other endpoint token", "fixture-other-token", identity.RolePlatformAdmin, func(r *uninstallauth.Request) { r.TokenHash = uninstallauth.TokenHash("fixture-other-token") }, false},
		{"no token", "", identity.RolePlatformAdmin, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := users.user
			users.user.Role = tc.role
			defer func() { users.user = user }()
			data := valid
			if tc.edit != nil {
				tc.edit(&data)
			}
			body, _ := json.Marshal(data)
			req := httptest.NewRequest(http.MethodPost, "https://fixture.test"+uninstallauth.Route, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if strings.Contains(res.Body.String(), valid.Password) {
				t.Fatal("credential leaked in HTTP response")
			}
			if !tc.allow {
				if res.Code != http.StatusForbidden {
					t.Fatalf("HTTP %d, want 403", res.Code)
				}
				return
			}
			var grant uninstallauth.Grant
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &grant) != nil || grant.Endpoint != "endpoint-one" || !grant.Verify(data.Target, signer.PublicKeyPEM(), time.Now()) {
				t.Fatalf("invalid grant: HTTP %d, endpoint %q", res.Code, grant.Endpoint)
			}
		})
	}
}

func TestLocalUninstallAuthorizationIsolatedPostgres(t *testing.T) {
	port, err := strconv.Atoi(os.Getenv("AXIVOW_UNINSTALL_FIXTURE_PORT"))
	if err != nil {
		t.Skip("isolated PostgreSQL fixture not configured")
	}
	cfg := postgres.Config{Host: "127.0.0.1", Port: port, Database: "postgres", User: "postgres", SSLMode: "disable"}
	if err := postgres.Migrate(cfg, "../../../migrations"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	agentToken, agentHash, err := identity.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	org := agentHash[:8] + "-" + agentHash[8:12] + "-" + agentHash[12:16] + "-" + agentHash[16:20] + "-" + agentHash[20:32]
	const password = "fixture-database-password"
	passwordHash, err := identity.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	user := identity.CreateUser{Username: "fixture-admin", Role: identity.RolePlatformAdmin, PasswordHash: passwordHash}
	role := identity.Role{Name: user.Role, DisplayName: "Fixture admin", Permissions: identity.PermissionsFor(user.Role)}
	if err := store.Bootstrap(ctx, identity.Organization{ID: org, Name: "local-uninstall-" + org}, []identity.Role{role}, user); err != nil {
		t.Fatal(err)
	}
	seeded, err := store.GetUserByUsername(ctx, org, user.Username)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateEnrollmentToken(ctx, org, agentHash, "windows", nil, time.Now().Add(time.Minute), seeded.ID); err != nil {
		t.Fatal(err)
	}
	install := "uninstall-http-" + org
	ep, err := store.EnrollAgent(ctx, org, agentHash, inventory.AgentEnrollment{Hostname: "fixture", OS: "windows", Architecture: "amd64", InstallationID: install, TokenHash: agentHash})
	if err != nil {
		t.Fatal(err)
	}
	signer, _, err := identity.LoadOrCreatePolicySigner(filepath.Join(t.TempDir(), "policy.pem"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(NewRouter(Options{Identity: store, Inventory: store, PolicySigner: signer, LoginMaxFailures: 5, LoginFailureWindow: time.Minute, LoginLockDuration: time.Minute}))
	t.Cleanup(server.Close)
	for _, credential := range []string{"wrong-password", password} {
		req := uninstallauth.Request{Target: uninstallauth.Target{Organization: org, Installation: install, Operation: "purge", Nonce: strings.Repeat("02", 32), TokenHash: agentHash}, Username: user.Username, Password: credential}
		payload, _ := json.Marshal(req)
		call, err := http.NewRequest(http.MethodPost, server.URL+uninstallauth.Route, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		call.Header.Set("Content-Type", "application/json")
		call.Header.Set("Authorization", "Bearer "+agentToken)
		response, err := server.Client().Do(call)
		if err != nil {
			t.Fatal(err)
		}
		var grant uninstallauth.Grant
		decodeErr := json.NewDecoder(response.Body).Decode(&grant)
		_ = response.Body.Close()
		if credential != password {
			if response.StatusCode != http.StatusForbidden {
				t.Fatalf("wrong password status=%d", response.StatusCode)
			}
		} else if response.StatusCode != http.StatusOK || decodeErr != nil || grant.Endpoint != ep.ID || !grant.Verify(req.Target, signer.PublicKeyPEM(), time.Now()) {
			t.Fatalf("valid local grant: status=%d endpoint=%q decode=%v", response.StatusCode, grant.Endpoint, decodeErr)
		}
	}
}
