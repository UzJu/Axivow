//go:build ignore

// Run only as root in the disposable Linux guest prepared by the fixture.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/internal/uninstallauth"
	"golang.org/x/sys/unix"
)

const fixture = "/axivow-console-fixture"
const fixtureToken = "isolated-wsl-fixture-agent-token"

func main() {
	if os.Geteuid() != 0 || os.Args[0] != fixture+"/guest-console" {
		log.Fatal("run only in the disposable fixture guest")
	}
	if _, err := os.Stat("/etc/axivow"); !errors.Is(err, os.ErrNotExist) {
		log.Fatal("unexpected existing machine configuration")
	}
	token := make([]byte, 24)
	_, err := rand.Read(token)
	must(err)
	password := fmt.Sprintf("fixture-%x", token)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	key, err := x509.MarshalPKIXPublicKey(public)
	must(err)
	var exchanges atomic.Int32
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		var request uninstallauth.Request
		if r.URL.Path != uninstallauth.Route || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+fixtureToken ||
			json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&request) != nil || request.Organization != "fixture-org" ||
			request.Installation != "fixture-install" || request.TokenHash != uninstallauth.TokenHash(fixtureToken) ||
			!uninstallauth.ValidOperation(request.Operation) || !uninstallauth.ValidNonce(request.Nonce) ||
			request.Username != "fixture-admin" || request.Password != password {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		grant := uninstallauth.Grant{Target: request.Target, Endpoint: "fixture-endpoint", Expires: time.Now().Add(20 * time.Second).Unix()}
		grant.Signature = ed25519.Sign(private, grant.Payload())
		_ = json.NewEncoder(w).Encode(grant)
	}))
	defer tls.Close()
	identity := "/etc/axivow/fixture-identity"
	must(os.MkdirAll(identity, 0700))
	for name, value := range map[string]string{"agent_token": fixtureToken, "installation.id": "fixture-install", "organization.id": "fixture-org"} {
		must(os.WriteFile(identity+"/"+name, []byte(value), 0600))
	}
	must(os.WriteFile(identity+"/policy_public_key.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: key}), 0600))
	ca := fixture + "/ca.pem"
	must(os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tls.Certificate().Raw}), 0600))
	config := "/etc/axivow/agent.yaml"
	must(os.WriteFile(config, []byte(fmt.Sprintf("backend:\n  endpoint: %q\n  grpc_addr: \"127.0.0.1:29443\"\nstate:\n  identity_dir: %q\n  policy_cache_file: \"/etc/axivow/fixture-policy.json\"\n  event_spool_file: \"/etc/axivow/fixture-events.jsonl\"\n", tls.URL, identity)), 0600))
	for _, tc := range []struct {
		name, operation, input, reason string
		calls                          int32
	}{
		{"wrong_password", "purge", "wrong-" + password, "credentials_denied", 1},
		{"cancel_password", "purge", "", "cancelled", 0},
		{"valid_password", "uninstall", password, "", 1},
	} {
		before := exchanges.Load()
		output, code := console(tc.operation, tc.input, ca, config)
		if bytes.Contains(output, []byte(password)) {
			log.Fatal(tc.name + ": password echoed")
		}
		if (tc.reason == "" && code != 0) || (tc.reason != "" && (code != 1 || !bytes.Contains(output, []byte(tc.reason)))) || exchanges.Load()-before != tc.calls {
			log.Fatalf("%s: exit=%d expected=%q exchanges=%d output=%s", tc.name, code, tc.reason, exchanges.Load()-before, output)
		}
		fmt.Printf("%s uid=%d exit=%d TLS_requests=%d password_echo=false\n", tc.name, os.Geteuid(), code, exchanges.Load()-before)
	}
	before := exchanges.Load()
	command := exec.Command(fixture+"/axivow-agent", "purge", "--require-password", "--config", config)
	command.Stdin = strings.NewReader("fixture-admin\n" + password + "\n")
	output, err := command.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !bytes.Contains(output, []byte("credentials_missing")) || exchanges.Load() != before {
		log.Fatalf("redirected credentials: %v, %s", err, output)
	}
	fmt.Printf("redirected_credentials uid=%d exit=%d TLS_requests=0\n", os.Geteuid(), exit.ExitCode())
}

func console(operation, password, ca, config string) ([]byte, int) {
	masterFD, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	must(err)
	master := os.NewFile(uintptr(masterFD), "ptmx")
	defer master.Close()
	must(unix.IoctlSetPointerInt(masterFD, unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(masterFD, unix.TIOCGPTN)
	must(err)
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	must(err)
	defer slave.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	args := []string{operation, "--config", config}
	if operation == "uninstall" {
		args = append(args, "--agent", "codex")
	}
	command := exec.CommandContext(ctx, fixture+"/axivow-agent", args...)
	command.Env = append(os.Environ(), "SSL_CERT_FILE="+ca)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	command.Stdin, command.Stdout, command.Stderr = slave, slave, slave
	must(command.Start())
	var output bytes.Buffer
	chunks := make(chan []byte, 16)
	go func() {
		defer close(chunks)
		var buffer [1024]byte
		for {
			n, err := master.Read(buffer[:])
			if n > 0 {
				chunks <- bytes.Clone(buffer[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	waitPrompt := func(prompt string) {
		for !bytes.Contains(output.Bytes(), []byte(prompt)) {
			select {
			case chunk, ok := <-chunks:
				if !ok {
					log.Fatalf("console ended before prompt: %s", output.Bytes())
				}
				output.Write(chunk)
			case <-ctx.Done():
				log.Fatalf("console timed out before prompt: %s", output.Bytes())
			}
		}
	}
	waitPrompt("平台管理员账号")
	_, err = io.WriteString(master, "fixture-admin\n")
	must(err)
	waitPrompt("平台管理员密码")
	for {
		state, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
		must(err)
		if state.Lflag&unix.ECHO == 0 {
			break
		}
		if ctx.Err() != nil {
			log.Fatal("echo remained enabled")
		}
		time.Sleep(time.Millisecond)
	}
	if password == "" {
		_, err = master.Write([]byte{3})
	} else {
		_, err = io.WriteString(master, password+"\n")
	}
	must(err)
	err = command.Wait()
	slave.Close()
	for chunk := range chunks {
		output.Write(chunk)
	}
	if err == nil {
		return output.Bytes(), 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return output.Bytes(), exit.ExitCode()
	}
	log.Fatal(err)
	return nil, -1
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
