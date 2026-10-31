package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"google.golang.org/grpc"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/jobs"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
	"github.com/UzJu/Axivow/backend/internal/transport/agentgrpc"
	httptransport "github.com/UzJu/Axivow/backend/internal/transport/http"
)

// bootstrapAdminUsername and bootstrapAdminPassword are the initial
// credentials seeded only on an empty database. The password is forced to
// change on first login and is never logged or returned by the API.
const (
	bootstrapAdminUsername = "admin"
	bootstrapAdminPassword = "123456"
	bootstrapOrgName       = "default"
	migrationsDir          = "backend/migrations"
)

func RunAPI(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if logger == nil {
		logger = slog.Default()
	}

	pgCfg := postgres.Config{
		Host:     cfg.Database.Host,
		Port:     cfg.Database.Port,
		Database: cfg.Database.Name,
		User:     cfg.Database.User,
		Password: cfg.Database.Password,
		SSLMode:  cfg.Database.SSLMode,
	}
	if err := postgres.Migrate(pgCfg, migrationsDir); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}

	store, err := postgres.New(ctx, pgCfg)
	if err != nil {
		return err
	}
	defer store.Close()

	if err := ensureBootstrapped(ctx, store, logger); err != nil {
		return fmt.Errorf("初始化组织与管理员失败: %w", err)
	}

	signer, signerCreated, err := identity.LoadOrCreatePolicySigner(cfg.PolicySigning.KeyPath)
	if err != nil {
		return fmt.Errorf("加载策略签名密钥: %w", err)
	}
	if signerCreated {
		logger.Info("已生成并持久化策略签名密钥", "key", cfg.PolicySigning.KeyPath)
	}

	handler := httptransport.NewRouter(httptransport.Options{
		Logger:              logger,
		Identity:            store,
		Inventory:           store,
		Assets:              store,
		Policies:            store,
		Runtime:             store,
		Assessments:         store,
		SessionIdle:         cfg.Session.IdleTimeout.D(),
		SessionAbsolute:     cfg.Session.AbsoluteTimeout.D(),
		EnrollmentTTL:       cfg.Enrollment.TokenTTL.D(),
		SkillUploadMaxBytes: cfg.Assets.SkillUploadMaxBytes,
		AgentReleasesDir:    cfg.AgentReleases.DirPath,
		PolicySigner:        signer,
		// 管理与 Agent API 共用同一监听，安装器不再需要独立的 Agent 端口。
		InstallerAgentPort: 0,
		InstallerGRPCPort:  portOf(cfg.GRPCAddr),
		LoginMaxFailures:   cfg.Auth.LoginMaxFailures,
		LoginFailureWindow: cfg.Auth.LoginFailureWindow.D(),
		LoginLockDuration:  cfg.Auth.LoginLockDuration.D(),
		TLSEnabled:         cfg.Session.CookiesSecure,
	})

	// Single HTTP listener: management API, agent enrollment and Skill upload
	// all share http_addr. Agent endpoints are authorized by the per-Agent
	// Bearer token, never by a client certificate.
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Agent gRPC control stream: no TLS credentials; every RPC carries
	// `authorization: Bearer <agent_token>` and is validated by interceptors.
	control := agentgrpc.NewServer(logger, store, store, store, store, signer,
		agentgrpc.WithAgentReleasesDir(cfg.AgentReleases.DirPath))
	grpcServer := grpc.NewServer(
		grpc.UnaryInterceptor(control.UnaryInterceptor),
		grpc.StreamInterceptor(control.StreamInterceptor),
	)
	agentv1.RegisterAgentControlServiceServer(grpcServer, control)

	grpcListener, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("监听 gRPC %s: %w", cfg.GRPCAddr, err)
	}

	serverErr := make(chan error, 2)
	go func() {
		logger.Info("Agent gRPC 已启动（Bearer 令牌认证）", "address", cfg.GRPCAddr)
		serverErr <- grpcServer.Serve(grpcListener)
	}()
	go func() {
		if cfg.TLS.Enabled {
			logger.Info("HTTP API 已启动（TLS）", "address", cfg.HTTPAddr)
			serverErr <- server.ListenAndServeTLS(cfg.TLS.CertPath, cfg.TLS.KeyPath)
			return
		}
		logger.Info("HTTP API 已启动（HTTP，经 NGINX 终止浏览器 TLS）", "address", cfg.HTTPAddr)
		serverErr <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		grpcServer.GracefulStop()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return nil
	case err := <-serverErr:
		grpcServer.Stop()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// portOf returns the numeric port of a validated host:port address.
func portOf(addr string) int {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(portStr)
	if err != nil {
		return 0
	}
	return n
}

// ResetAdminPassword is the controlled offline recovery path: it sets a new
// one-time password for an account and forces a change on next login. It never
// recreates accounts or resets other data.
func ResetAdminPassword(ctx context.Context, logger *slog.Logger, cfg config.Config, username, password string) (string, error) {
	pgCfg := postgres.Config{
		Host: cfg.Database.Host, Port: cfg.Database.Port, Database: cfg.Database.Name,
		User: cfg.Database.User, Password: cfg.Database.Password, SSLMode: cfg.Database.SSLMode,
	}
	store, err := postgres.New(ctx, pgCfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	org, err := store.GetOrganization(ctx)
	if err != nil {
		return "", err
	}
	hash, err := identity.HashPassword(password)
	if err != nil {
		return "", err
	}
	if _, err := store.ResetPasswordByUsername(ctx, org.ID, username, hash, true); err != nil {
		return "", err
	}
	logger.Warn("已重置账号密码（离线恢复），下次登录必须改密", "username", username)
	return org.ID, nil
}

func RunWorker(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if logger == nil {
		logger = slog.Default()
	}
	pgCfg := postgres.Config{
		Host: cfg.Database.Host, Port: cfg.Database.Port, Database: cfg.Database.Name,
		User: cfg.Database.User, Password: cfg.Database.Password, SSLMode: cfg.Database.SSLMode,
	}
	if err := postgres.Migrate(pgCfg, migrationsDir); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}
	store, err := postgres.New(ctx, pgCfg)
	if err != nil {
		return err
	}
	defer store.Close()
	worker := jobs.NewAssessmentWorker(logger, store, 3*time.Second)
	return worker.Run(ctx)
}

// ensureBootstrapped seeds the single Organization, built-in roles and the
// admin account exactly once, on an empty database. It never re-creates the
// default credentials on an already-seeded database.
func ensureBootstrapped(ctx context.Context, store identity.Store, logger *slog.Logger) error {
	bootstrapped, err := store.IsBootstrapped(ctx)
	if err != nil {
		return err
	}
	if bootstrapped {
		return nil
	}

	adminHash, err := identity.HashPassword(bootstrapAdminPassword)
	if err != nil {
		return err
	}

	org := identity.Organization{ID: newUUID(), Name: bootstrapOrgName}
	roles := make([]identity.Role, 0, len(identity.BuiltinRoles))
	for name, perms := range identity.BuiltinRoles {
		roles = append(roles, identity.Role{
			Name:        name,
			DisplayName: identity.RoleDisplayNames[name],
			Permissions: perms,
		})
	}
	admin := identity.CreateUser{
		Username:           bootstrapAdminUsername,
		DisplayName:        "管理员",
		Role:               identity.RolePlatformAdmin,
		PasswordHash:       adminHash,
		MustChangePassword: true,
	}
	if err := store.Bootstrap(ctx, org, roles, admin); err != nil {
		return err
	}
	logger.Info("已初始化默认组织与管理员账号（首次登录需改密）")
	return nil
}

// newUUID returns a random RFC 4122 version 4 UUID string.
func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand 失败: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
