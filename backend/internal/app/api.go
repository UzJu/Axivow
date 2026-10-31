package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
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

	ca, err := identity.NewCA()
	if err != nil {
		return fmt.Errorf("生成 Agent CA: %w", err)
	}

	handler := httptransport.NewRouter(httptransport.Options{
		Logger:              logger,
		Identity:            store,
		Inventory:           store,
		Assets:              store,
		Policies:            store,
		Runtime:             store,
		Assessments:         store,
		CA:                  ca,
		SessionIdle:         cfg.Session.IdleTimeout.D(),
		SessionAbsolute:     cfg.Session.AbsoluteTimeout.D(),
		EnrollmentTTL:       cfg.Enrollment.TokenTTL.D(),
		SkillUploadMaxBytes: cfg.Assets.SkillUploadMaxBytes,
		LoginMaxFailures:    cfg.Auth.LoginMaxFailures,
		LoginFailureWindow:  cfg.Auth.LoginFailureWindow.D(),
		LoginLockDuration:   cfg.Auth.LoginLockDuration.D(),
	})

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	serverErr := make(chan error, 1)
	go func() {
		logger.Info("Backend API 已启动", "address", cfg.HTTPAddr)
		serverErr <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return nil
	case err := <-serverErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func RunWorker(ctx context.Context, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("Backend Worker 基础进程已启动；尚未装配后台任务")
	<-ctx.Done()
	logger.Info("Backend Worker 正在退出")
	return nil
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
