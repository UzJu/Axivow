package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/internal/uninstallauth"
)

const machineUninstallRequired = "Axivow 卸载需要系统管理员权限和有端点卸载权限的平台管理员密码。"

// A single invocation obtains and consumes its own signed challenge in memory.
// Keep independent of --config, which can point to a per-user YAML file.
func checkLocalUninstall(operation string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	elevated := platform.HasMachineUninstallPrivilege()
	reason := localUninstallDenial(ctx, elevated, operation, loadUninstallTarget, promptUninstallCredentials, requestUninstallGrant, rand.Reader)
	if reason == "" {
		return nil
	}
	return reportLocalUninstallDenial(elevated, operation, reason)
}

func reportLocalUninstallDenial(elevated bool, operation, reason string) error {
	fallback := ""
	if elevated {
		if cfg, err := config.Load(machineConfigPath()); err == nil && cfg.IdentityDirPath() != "" {
			if platform.SecurePrivateDir(cfg.IdentityDirPath()) == nil {
				fallback = filepath.Join(cfg.IdentityDirPath(), runtime.UninstallDenialFile)
			}
		}
	} else if u, err := user.Current(); err == nil && u.HomeDir != "" {
		fallback = filepath.Join(u.HomeDir, ".axivow", runtime.UninstallDenialFile)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := runtime.ReportUninstallDenial(ctx, fallback, reason, operation); err != nil {
		return fmt.Errorf("%s (%s) 拒绝事件写入失败： %w", machineUninstallRequired, reason, err)
	}
	return fmt.Errorf("%s (%s) 拒绝事件已记录。", machineUninstallRequired, reason)
}

type uninstallTarget struct {
	baseURL  string
	identity enrollment.Identity
	key      []byte
}

func machineConfigPath() string {
	if goruntime.GOOS == "windows" {
		return filepath.Join(platform.DefaultStateDir(), "agent.yaml")
	}
	return "/etc/axivow/agent.yaml"
}

func loadUninstallTarget() (uninstallTarget, error) {
	cfg, err := config.Load(machineConfigPath())
	if err != nil || cfg.Backend.Offline {
		return uninstallTarget{}, errors.New("machine configuration unavailable")
	}
	base, err := url.Parse(cfg.Backend.Endpoint)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return uninstallTarget{}, errors.New("HTTPS control plane required")
	}
	id, err := enrollment.LoadIdentity(cfg.IdentityDirPath())
	if err != nil || id.OrganizationID == "" {
		return uninstallTarget{}, errors.New("enrollment unavailable")
	}
	key, err := os.ReadFile(filepath.Join(cfg.IdentityDirPath(), "policy_public_key.pem"))
	if err != nil {
		return uninstallTarget{}, err
	}
	return uninstallTarget{base.String(), id, key}, nil
}

func localUninstallDenial(ctx context.Context, elevated bool, operation string,
	load func() (uninstallTarget, error),
	prompt func(context.Context) (string, []byte, string),
	exchange func(context.Context, uninstallTarget, uninstallauth.Request) (uninstallauth.Grant, string),
	entropy io.Reader,
) string {
	if !elevated {
		return "os_admin_required"
	}
	if !uninstallauth.ValidOperation(operation) {
		return "invalid_operation"
	}
	target, err := load()
	if err != nil {
		return "authorization_unavailable"
	}
	username, password, denial := prompt(ctx)
	defer clear(password)
	if denial != "" {
		return denial
	}
	if username == "" || len(password) == 0 {
		return "credentials_missing"
	}
	if ctx.Err() != nil {
		return "cancelled"
	}
	var nonce [32]byte
	if _, err := io.ReadFull(entropy, nonce[:]); err != nil {
		return "authorization_unavailable"
	}
	req := uninstallauth.Request{Target: uninstallauth.Target{
		Organization: target.identity.OrganizationID, Installation: target.identity.InstallationID,
		TokenHash: uninstallauth.TokenHash(target.identity.AgentToken), Operation: operation, Nonce: hex.EncodeToString(nonce[:]),
	}, Username: username, Password: string(password)}
	grant, denial := exchange(ctx, target, req)
	if ctx.Err() != nil {
		return "cancelled"
	}
	if denial != "" {
		return denial
	}
	if !grant.Verify(req.Target, target.key, time.Now()) {
		return "invalid_authorization"
	}
	return ""
}

func promptUninstallCredentials(ctx context.Context) (string, []byte, string) {
	return readUninstallCredentials(ctx, os.Stdin, os.Stderr)
}

func readUninstallCredentials(ctx context.Context, input *os.File, output io.Writer) (string, []byte, string) {
	fd := int(input.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return "", nil, "credentials_missing"
	}
	type result struct {
		username string
		password []byte
		err      error
	}
	done := make(chan result, 1)
	go func() {
		fmt.Fprint(output, "平台管理员账号（Ctrl+C 取消）：")
		// Read at most one line without reading ahead into the password prompt.
		reader := bufio.NewReaderSize(io.LimitReader(input, 256), 256)
		name, err := reader.ReadString('\n')
		name = strings.TrimSpace(name)
		if err != nil || name == "" {
			done <- result{err: err}
			return
		}
		fmt.Fprint(output, "平台管理员密码：")
		password, err := term.ReadPassword(fd)
		fmt.Fprintln(output)
		done <- result{name, password, err}
	}()
	select {
	case <-ctx.Done():
		_ = term.Restore(fd, state)
		fmt.Fprintln(output)
		return "", nil, "cancelled"
	case r := <-done:
		if r.err != nil {
			return "", r.password, "cancelled"
		}
		return r.username, r.password, ""
	}
}

func requestUninstallGrant(ctx context.Context, target uninstallTarget, req uninstallauth.Request) (uninstallauth.Grant, string) {
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	body, err := json.Marshal(req)
	if err != nil {
		return uninstallauth.Grant{}, "authorization_unavailable"
	}
	defer clear(body)
	call, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(target.baseURL, "/")+uninstallauth.Route, bytes.NewReader(body))
	if err != nil {
		return uninstallauth.Grant{}, "authorization_unavailable"
	}
	call.Header.Set("Content-Type", "application/json")
	call.Header.Set("Authorization", "Bearer "+target.identity.AgentToken)
	resp, err := client.Do(call)
	if err != nil {
		return uninstallauth.Grant{}, "authorization_unavailable"
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return uninstallauth.Grant{}, "credentials_denied"
	}
	var grant uninstallauth.Grant
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&grant) != nil {
		return grant, "authorization_unavailable"
	}
	return grant, ""
}
