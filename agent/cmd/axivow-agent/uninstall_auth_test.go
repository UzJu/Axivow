package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/internal/uninstallauth"
)

func TestLocalUninstallRequiresPasswordEvenWhenElevated(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	target := uninstallTarget{identity: enrollment.Identity{OrganizationID: "org-one", InstallationID: "install-one", AgentToken: "token-one"}, key: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})}
	load := func() (uninstallTarget, error) { return target, nil }
	sign := func(req uninstallauth.Request) uninstallauth.Grant {
		return uninstallauth.Grant{Target: req.Target, Endpoint: "endpoint-one", Expires: time.Now().Add(20 * time.Second).Unix()}
	}
	var consumed uninstallauth.Grant
	for _, tc := range []struct {
		name, reason, promptReason, password string
		elevated                             bool
		wantExchange                         bool
	}{
		{"ordinary_process", "os_admin_required", "", "", false, false},
		{"elevated_missing_password", "credentials_missing", "", "", true, false},
		{"elevated_noninteractive", "credentials_missing", "credentials_missing", "", true, false},
		{"elevated_cancelled", "cancelled", "cancelled", "", true, false},
		{"elevated_bad_password", "credentials_denied", "", "wrong", true, true},
		{"elevated_valid_password", "", "", "fixture-secret", true, true},
		{"replay", "invalid_authorization", "", "fixture-secret", true, true},
		{"expired", "invalid_authorization", "", "fixture-secret", true, true},
		{"wrong_org", "invalid_authorization", "", "fixture-secret", true, true},
		{"wrong_installation", "invalid_authorization", "", "fixture-secret", true, true},
		{"wrong_endpoint_token", "invalid_authorization", "", "fixture-secret", true, true},
		{"wrong_operation", "invalid_authorization", "", "fixture-secret", true, true},
		{"tampered_endpoint", "invalid_authorization", "", "fixture-secret", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, op := range []string{"purge", "uninstall"} {
				password := []byte(tc.password)
				called := false
				got := localUninstallDenial(context.Background(), tc.elevated, op, load, func(context.Context) (string, []byte, string) { return "admin", password, tc.promptReason }, func(_ context.Context, _ uninstallTarget, req uninstallauth.Request) (uninstallauth.Grant, string) {
					called = true
					if req.Password != "fixture-secret" {
						return uninstallauth.Grant{}, "credentials_denied"
					}
					grant := sign(req)
					switch tc.name {
					case "replay":
						return consumed, ""
					case "expired":
						grant.Expires = time.Now().Add(-time.Second).Unix()
					case "wrong_org":
						grant.Organization = "org-two"
					case "wrong_installation":
						grant.Installation = "install-two"
					case "wrong_endpoint_token":
						grant.TokenHash = uninstallauth.TokenHash("token-two")
					case "wrong_operation":
						grant.Operation += "-different"
					}
					grant.Signature = ed25519.Sign(private, grant.Payload())
					if tc.name == "tampered_endpoint" {
						grant.Endpoint = "endpoint-two"
					}
					if tc.reason == "" {
						consumed = grant
					}
					return grant, ""
				}, rand.Reader)
				if got != tc.reason || called != tc.wantExchange {
					t.Fatalf("%s: got reason %q, exchanged=%v", op, got, called)
				}
				for _, b := range password {
					if b != 0 {
						t.Fatal("password buffer was not cleared")
					}
				}
			}
		})
	}
}

func TestUninstallCredentialPromptRejectsRedirectedInput(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	_, err = io.WriteString(writer, "admin\nyes\n")
	_ = writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	if name, password, reason := readUninstallCredentials(context.Background(), reader, io.Discard); name != "" || len(password) != 0 || reason != "credentials_missing" {
		t.Fatalf("redirected input returned username %q, %d password bytes, reason %q", name, len(password), reason)
	}
}

func TestLocalUninstallEntropyFailurePreventsCredentialExchange(t *testing.T) {
	for _, entropy := range []io.Reader{
		iotest.ErrReader(io.ErrClosedPipe),
		io.MultiReader(strings.NewReader("short random prefix"), iotest.ErrReader(io.ErrClosedPipe)),
	} {
		password := []byte("fixture-password")
		reason := localUninstallDenial(context.Background(), true, "purge",
			func() (uninstallTarget, error) { return uninstallTarget{}, nil },
			func(context.Context) (string, []byte, string) { return "fixture-admin", password, "" },
			func(context.Context, uninstallTarget, uninstallauth.Request) (uninstallauth.Grant, string) {
				t.Fatal("credentials must stay local when entropy fails")
				return uninstallauth.Grant{}, ""
			}, entropy)
		if reason != "authorization_unavailable" || !bytes.Equal(password, make([]byte, len(password))) {
			t.Fatalf("expected denial and cleared password buffer, got reason %q", reason)
		}
	}
}
