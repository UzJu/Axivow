package httptransport

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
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

func (uninstallAuthInventory) ClaimLocalUninstallChallenge(context.Context, string, string, string, string, string) (bool, error) {
	return true, nil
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
	if err := store.Bootstrap(ctx, identity.Organization{ID: org, Name: "local-uninstall-" + org}, []identity.Role{role, {Name: identity.RoleViewer, DisplayName: "Fixture viewer", Permissions: identity.PermissionsFor(identity.RoleViewer)}}, user); err != nil {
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
	makeRouter := func(db *postgres.Store) http.Handler {
		return NewRouter(Options{Identity: db, Inventory: db, Runtime: db, Actions: runtime.NewActionService(db, nil, nil), PolicySigner: signer, LoginMaxFailures: 5, LoginFailureWindow: time.Minute, LoginLockDuration: time.Minute})
	}
	servers := []*httptest.Server{server, httptest.NewTLSServer(makeRouter(store))}
	t.Cleanup(servers[1].Close)
	submit := func(peer *httptest.Server, nonce string) int {
		input := uninstallauth.Request{Target: uninstallauth.Target{Organization: org, Installation: install, Operation: "purge", Nonce: nonce, TokenHash: agentHash}, Username: user.Username, Password: password}
		body, _ := json.Marshal(input)
		request, err := http.NewRequest(http.MethodPost, peer.URL+uninstallauth.Route, bytes.NewReader(body))
		if err != nil {
			return -1
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+agentToken)
		response, err := peer.Client().Do(request)
		if err != nil {
			return -2
		}
		defer response.Body.Close()
		// The replay assertions concern issuance, independent of local grant use.
		_, _ = io.Copy(io.Discard, response.Body)
		return response.StatusCode
	}
	challenge := strings.Repeat("ab", 32)
	statuses := make(chan int, 2)
	for _, peer := range servers {
		go func() { statuses <- submit(peer, challenge) }()
	}
	first, second := <-statuses, <-statuses
	if !((first == http.StatusOK && second == http.StatusForbidden) || (second == http.StatusOK && first == http.StatusForbidden)) {
		t.Fatalf("concurrent challenge claims: %d, %d", first, second)
	}
	reopened, err := postgres.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	restarted := httptest.NewTLSServer(makeRouter(reopened))
	t.Cleanup(restarted.Close)
	if status := submit(restarted, strings.ToUpper(challenge)); status != http.StatusForbidden {
		t.Fatalf("previously issued challenge after server reopen: %d", status)
	}
	droppedNonce := strings.Repeat("ef", 32)
	dropped := make(chan int, 1)
	handler := makeRouter(reopened)
	lostResponse := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buffer := httptest.NewRecorder()
		handler.ServeHTTP(buffer, r)
		dropped <- buffer.Code
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(lostResponse.Close)
	if status := submit(lostResponse, droppedNonce); status != -2 || <-dropped != http.StatusOK {
		t.Fatalf("response loss after issuance was not reproduced: %d", status)
	}
	if status := submit(restarted, droppedNonce); status != http.StatusForbidden {
		t.Fatalf("grant was issued again after a lost reply: %d", status)
	}
	if status := submit(restarted, strings.Repeat("cd", 32)); status != http.StatusOK {
		t.Fatalf("new password exchange: %d", status)
	}
	t.Run("operator_report_and_explicit_credential_revoke", func(t *testing.T) {
		testUninstallVerificationRoute(t, store, restarted, seeded, ep.ID, install, org, agentHash)
	})
}

func TestLocalUninstallAuthorizationRejectsSpoofedTLSForwarding(t *testing.T) {
	const agentToken = "fixture-agent-token"
	const password = "fixture-password"
	hash, err := identity.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	users := &uninstallAuthUsers{user: identity.User{Username: "fixture-admin", OrganizationID: "org-one", Role: identity.RolePlatformAdmin, PasswordHash: hash}}
	signer, _, err := identity.LoadOrCreatePolicySigner(filepath.Join(t.TempDir(), "policy.pem"))
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Identity: users, Inventory: uninstallAuthInventory{}, PolicySigner: signer, LoginMaxFailures: 20, LoginFailureWindow: time.Minute, LoginLockDuration: time.Minute}
	body, err := json.Marshal(uninstallauth.Request{
		Target:   uninstallauth.Target{Organization: "org-one", Installation: "install-one", TokenHash: uninstallauth.TokenHash(agentToken), Operation: "purge", Nonce: strings.Repeat("02", 32)},
		Username: users.user.Username, Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, scheme, peer string
		allowProxy         bool
		headers            []string
		want               int
	}{
		{"direct TLS", "https", "192.0.2.2:23000", false, nil, http.StatusOK},
		{"forged with default settings", "http", "192.0.2.1:23000", false, []string{"https"}, http.StatusForbidden},
		{"untrusted peer", "http", "192.0.2.2:23000", true, []string{"https"}, http.StatusForbidden},
		{"configured dedicated peer", "http", "192.0.2.1:23000", true, []string{"https"}, http.StatusOK},
		{"configured peer over plaintext", "http", "192.0.2.1:23000", true, []string{"http"}, http.StatusForbidden},
		{"conflicting headers", "http", "192.0.2.1:23000", true, []string{"https", "http"}, http.StatusForbidden},
		{"list header", "http", "192.0.2.1:23000", true, []string{"https, http"}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := opts
			if tc.allowProxy {
				input.LocalUninstallTrustedTLSProxyIPs = []netip.Addr{netip.MustParseAddr("192.0.2.1")}
			}
			req := httptest.NewRequest(http.MethodPost, tc.scheme+"://fixture.test"+uninstallauth.Route, bytes.NewReader(body))
			req.RemoteAddr = tc.peer
			req.Header.Set("Authorization", "Bearer "+agentToken)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Forwarded-For", "192.0.2.1")
			for _, proto := range tc.headers {
				req.Header.Add("X-Forwarded-Proto", proto)
			}
			response := httptest.NewRecorder()
			NewRouter(input).ServeHTTP(response, req)
			if response.Code != tc.want {
				t.Fatalf("HTTP %d, want %d", response.Code, tc.want)
			}
		})
	}
}
