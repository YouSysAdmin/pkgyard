package servercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	logger "github.com/yousysadmin/go-logger"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/ca"
	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/tlsutils"
	"github.com/yousysadmin/pkgyard/internal/database/postgres"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	"github.com/yousysadmin/pkgyard/internal/domain/publish"
	"github.com/yousysadmin/pkgyard/internal/domain/webhook"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
	"github.com/yousysadmin/pkgyard/pkg"
)

// shutdownTimeout bounds the wait for in-flight requests.
const shutdownTimeout = 15 * time.Second

func newServeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the server: API, repositories and console",
		Long: "Start a server. Several can run against one database. Exactly one\n" +
			"of them should carry --init so the schema has a single author.",
		Args: usage.NoArgs,
		RunE: runServe,
	}
	cmd.Flags().Bool("init", false, "apply pending database migrations before starting, exactly one server should")

	return cmd
}

// buildLogger turns the logging config into exactly one sink.
func buildLogger(cfg env.LoggingConfig) (*slog.Logger, error) {
	format := cmp.Or(cfg.Format, logger.FormatJSON)

	output := cmp.Or(cfg.Output, logger.OutputStdout)

	return logger.New(logger.Sink{Level: cfg.Level, Output: output, Format: format, Color: cfg.Color && format == logger.FormatText})
}

// openStore loads the config and opens the database: what a command that only reads and writes rows needs, without
// the blob store, so set-password works while it cannot be reached.
func openStore(cmd *cobra.Command, migrate bool) (*env.Runtime, error) {
	configPath, _ := cmd.Flags().GetString("config")
	cfg, err := env.Load(configPath)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config invalid: %w", err)
	}

	log, err := buildLogger(cfg.Logging)
	if err != nil {
		return nil, fmt.Errorf("init logger: %w", err)
	}

	slog.SetDefault(log)

	pool := postgres.Pool{MaxOpen: cfg.Database.MaxOpenConns, MaxIdle: cfg.Database.MaxIdleConns, MaxLifetime: cfg.Database.MaxLifetime}
	db, err := postgres.Open(cmd.Context(), cfg.Database.DSN, migrate, pool)
	if err != nil {
		return nil, err
	}

	if len(cfg.Database.ReplicaDSNs) > 0 {
		err = db.OpenReplicas(cfg.Database.ReplicaDSNs, pool, cfg.Database.ReplicaMaxLag, cfg.Database.ReplicaCheckInterval)
		if err != nil {
			_ = db.Close()

			return nil, err
		}
	}

	cr := crypto.New(cfg.Crypto.EncryptionKey)

	return &env.Runtime{
		Config: cfg,
		Log:    log,
		DB:     db,
		Store:  postgres.BindStore(db),
		Crypto: cr,
		Events: eventbus.New(),
	}, nil
}

// openRuntime is openStore with the blob store, everything the server runs with.
func openRuntime(cmd *cobra.Command, migrate bool) (*env.Runtime, error) {
	rt, err := openStore(cmd, migrate)
	if err != nil {
		return nil, err
	}

	if rt.Blob, err = openBlobs(cmd.Context(), rt.Config.Storage, rt.Config.Storage.Backend); err != nil {
		_ = rt.DB.Close()

		return nil, fmt.Errorf("blob store: %w", err)
	}

	return rt, nil
}

// httpsListener builds the TLS setup of the HTTP listener from server.tls. A self certificate is signed by an
// authority made for this process, served with it.
func httpsListener(rt *env.Runtime) (*tlsutils.Result, error) {
	t := rt.Config.Server.TLS

	return tlsutils.Build(tlsutils.Options{
		Mode:  t.Mode,
		Cert:  t.Cert,
		Key:   t.Key,
		Hosts: rt.Config.TLSHosts(),
		Sign: func(hosts []string) ([]byte, []byte, error) {
			authority, err := ca.New(pkg.AppName)
			if err != nil {
				return nil, nil, err
			}

			certPEM, keyPEM, err := authority.SignServer(hosts)
			if err != nil {
				return nil, nil, err
			}

			return append(certPEM, authority.CertPEM()...), keyPEM, nil
		},
		ACMEEmail:     t.ACME.Email,
		ACMECacheDir:  t.ACME.CacheDir,
		ACMEHTTPAddr:  t.ACME.HTTPAddr,
		ACMEDirectory: t.ACME.Directory,
		Log:           rt.Log,
	})
}

// bootstrapAdmin creates the first account from config on an empty installation.
func bootstrapAdmin(ctx context.Context, rt *env.Runtime) error {
	if rt.Config.Auth.BootstrapEmail == "" {
		return nil
	}

	n, err := rt.Store.User.Count(ctx)
	if err != nil || n > 0 {
		return err
	}

	hash, err := auth.HashPassword(rt.Config.Auth.BootstrapPassword)
	if err != nil {
		return fmt.Errorf("auth.bootstrap_password: %w", err)
	}

	u := &usermodel.User{ID: ids.New(), Email: rt.Config.Auth.BootstrapEmail, PasswordHash: hash, Role: usermodel.RoleAdmin}
	if err := rt.Store.User.Put(ctx, u); err != nil {
		return err
	}

	rt.Log.Info("bootstrap administrator created", "email", u.Email)

	return nil
}

func runServe(cmd *cobra.Command, _ []string) error {
	initDB, _ := cmd.Flags().GetBool("init")
	rt, err := openRuntime(cmd, initDB)
	if err != nil {
		return err
	}

	defer func() { _ = rt.DB.Close() }()

	rt.Log.Info(pkg.AppName+" starting", "version", pkg.Version, "init", initDB, "config", rt.Config.Source)
	if rt.Config.Server.PublicURL == "" {
		rt.Log.Warn("server.public_url is not set: passkeys, the Secure session cookie and single sign-on need it")
	}

	if err := bootstrapAdmin(cmd.Context(), rt); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The background workers outlive the HTTP shutdown, which may still hand them work, and end before the
	// database closes.
	work, stopWork := context.WithCancel(cmd.Context())
	var wg sync.WaitGroup
	defer func() {
		stopWork()
		wg.Wait()
	}()

	wg.Go(func() { sweep(work, rt) })

	publisher := publish.New(rt)
	rt.Publisher = publisher
	wg.Go(func() { publisher.Run(work) })

	dispatcher := webhook.Dispatch(rt)
	wg.Go(func() { dispatcher.Run(work) })

	ahead := mirror.New(rt)
	syncer := oci.NewSyncer(rt, ahead)
	rt.Syncer = syncer
	wg.Go(func() { syncer.Run(work) })

	refresher := mirror.NewRefresher(rt, ahead)
	rt.Refresher = refresher
	wg.Go(func() { refresher.Run(work) })

	errCh := make(chan error, 1)

	https, err := httpsListener(rt)
	if err != nil {
		return fmt.Errorf("https: %w", err)
	}

	srv := server.New(rt)

	go func() {
		if err := srv.Start(rt.Config.Server.Addr, https.Config); err != nil {
			errCh <- fmt.Errorf("http listener: %w", err)
		}
	}()

	// The ACME challenge listener. A failure leaves the console up on its current certificate,
	// issuance is what stops working.
	if https.HTTP != nil {
		go func() {
			rt.Log.Info("acme challenge listener open", "addr", https.HTTP.Addr, "hosts", rt.Config.TLSHosts())

			if err := https.HTTP.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				rt.Log.Error("acme challenge listener failed, certificates will not be issued", "addr", https.HTTP.Addr, "err", err)
			}
		}()
	}

	select {
	case <-ctx.Done():
		rt.Log.Info("shutting down")
	case err := <-errCh:
		rt.Log.Error("listener failed", "err", err)
		stop()

		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		rt.Log.Warn("http shutdown", "err", err)
	}

	if https.HTTP != nil {
		_ = https.HTTP.Shutdown(shutdownCtx)
	}

	return nil
}
