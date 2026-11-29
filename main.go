// web is the server-rendered Fachschaft website.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fachschaftinformatik/web/controller"
	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/config"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/email"
	"github.com/fachschaftinformatik/web/model/events"
	"github.com/fachschaftinformatik/web/model/exams"
	"github.com/fachschaftinformatik/web/model/media"
	"github.com/fachschaftinformatik/web/model/meetings"
	"github.com/fachschaftinformatik/web/model/members"
	"github.com/fachschaftinformatik/web/model/organization"
	"github.com/fachschaftinformatik/web/model/posts"
	"github.com/fachschaftinformatik/web/model/users"
	"github.com/fachschaftinformatik/web/storage"
	"github.com/fachschaftinformatik/web/storage/disk"
	"github.com/fachschaftinformatik/web/storage/s3"
)

// Version is injected by the image build.
var Version = "dev"

// Revision identifies the source commit independently of the release version.
var Revision string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("web", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:8090", "HTTP listen address")
	databasePath := flags.String("database", "data/sqlite.db", "Writable SQLite database path")
	blobs := flags.String("blobs", "", "Local object directory; otherwise use configured S3 or blobs beside the database")
	migrate := flags.Bool("migrate-only", false, "Apply database schema migrations and exit without loading site settings")
	backup := flags.String("backup-to", "", "Save a verified SQLite snapshot to a new file and exit")
	backupTimeout := flags.Duration("backup-timeout", 5*time.Minute, "Maximum time for SQLite snapshot and verification")
	importRegulations := flags.String("import-regulations", "", "Import reviewed regulation PDFs from a directory into configured file storage and exit")
	version := flags.Bool("version", false, "Print application version")
	health := flags.String("check-health", "", "Check a running application's health URL and exit")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if *backup != "" {
		if *migrate || *importRegulations != "" || *version || *health != "" {
			return errors.New("-backup-to cannot be combined with another command mode")
		}
		if *backupTimeout <= 0 {
			return errors.New("-backup-timeout must be positive")
		}
		ctx, cancel := context.WithTimeout(ctx, *backupTimeout)
		defer cancel()
		return database.Backup(ctx, *databasePath, *backup)
	}
	if *version {
		fmt.Println(Version)
		return nil
	}
	if *health != "" {
		client := &http.Client{Timeout: 3 * time.Second}
		response, err := client.Get(*health)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("health check returned HTTP %d", response.StatusCode)
		}
		return nil
	}
	if *migrate {
		return database.MigrateContext(ctx, *databasePath, log.Default())
	}
	app, err := newApplication(ctx, *databasePath, *blobs)
	if err != nil {
		return err
	}
	defer app.Close()
	if *importRegulations != "" {
		return app.exams.ImportRegulationDocuments(ctx, *importRegulations)
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	return serve(ctx, listener, app.handler)
}

func serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	log.Printf("Web %s: http://%s/", Version, listener.Addr())
	select {
	case err := <-result:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		if err := <-result; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

type application struct {
	handler http.Handler
	db      *sql.DB
	exams   *exams.Service
	local   *disk.Store
	cancel  context.CancelFunc
	done    chan struct{}
}

func newApplication(ctx context.Context, databasePath, blobPath string) (_ *application, err error) {
	cfg := config.New()
	if err := cfg.ValidateDomains(); err != nil {
		return nil, err
	}
	origin, err := url.Parse(cfg.Domain)
	if err != nil || origin.Host == "" || (origin.Scheme != "http" && origin.Scheme != "https") || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" {
		return nil, errors.New("DOMAIN must be an absolute HTTP or HTTPS URL")
	}
	if err := os.MkdirAll(filepath.Dir(databasePath), 0700); err != nil {
		return nil, err
	}
	app := &application{}
	defer func() {
		if err != nil {
			err = errors.Join(err, app.Close())
		}
	}()
	var objects storage.Provider
	if blobPath != "" || cfg.S3Endpoint == "" {
		if blobPath == "" {
			blobPath = filepath.Join(filepath.Dir(databasePath), "blobs")
		}
		app.local, err = disk.New(blobPath)
		if err != nil {
			return nil, fmt.Errorf("open local object store: %w", err)
		}
		if err := app.local.CheckWritable(); err != nil {
			return nil, fmt.Errorf("check local object store: %w", err)
		}
		objects = app.local
	} else {
		client, err := s3.NewClient(cfg)
		if err != nil {
			return nil, fmt.Errorf("configure S3: %w", err)
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = client.CheckBucket(checkCtx)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("check S3 bucket access: %w", err)
		}
		objects = client
	}
	objects = storage.RetainObjects(objects)
	if err := database.MigrateContext(ctx, databasePath, log.Default()); err != nil {
		return nil, fmt.Errorf("migrate SQLite: %w", err)
	}
	db, err := database.OpenContext(ctx, databasePath)
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	app.db = db
	team, err := members.Open(ctx, db)
	if err != nil {
		return nil, err
	}
	publications, err := meetings.NewStore(db, objects)
	if err != nil {
		return nil, err
	}
	org, err := organization.NewStore(ctx, db)
	if err != nil {
		return nil, err
	}
	identity := users.NewService(db, cfg.Domain, users.DomainPolicy{Registration: cfg.RegistrationDomains, Accounts: cfg.AccountDomains})
	examDocuments := exams.NewService(db, objects)
	app.exams = examDocuments
	buildVersion := Version
	if cfg.AppVersion != "" {
		buildVersion = cfg.AppVersion
	}
	auditStore := audit.NewStore(db)
	app.handler, err = controller.New(controller.Services{
		FeedbackMail:  email.NewSender(cfg, org),
		Audit:         auditStore,
		BuildVersion:  buildVersion,
		BuildRevision: Revision,
		Ready:         app.ready,
		Users:         identity, Exams: examDocuments, Members: team, Meetings: publications, Organization: org,
		Posts: posts.NewService(db), Media: media.NewService(db, objects), Events: events.NewService(db, objects),
	}, origin.Scheme == "https")
	if err != nil {
		return nil, err
	}
	router := app.handler
	app.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.ServeHTTP(w, r.WithContext(audit.WithRecorder(r.Context(), auditStore)))
	})
	maintenanceCtx, cancel := context.WithCancel(audit.WithRecorder(ctx, auditStore))
	app.cancel, app.done = cancel, make(chan struct{})
	go func() {
		defer close(app.done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		sender := email.NewSender(cfg, org)
		for {
			if err := examDocuments.CleanupBlobs(maintenanceCtx); err != nil && maintenanceCtx.Err() == nil {
				log.Printf("Exam document maintenance: %v", err)
			}
			if err := publications.CleanupBlobs(maintenanceCtx); err != nil && maintenanceCtx.Err() == nil {
				log.Printf("Meeting file maintenance: %v", err)
			}
			var err error
			if cfg.SMTPHost != "" {
				err = identity.DeliverMail(maintenanceCtx, sender)
				if err := examDocuments.DeliverSubmissionMail(maintenanceCtx, sender); err != nil && maintenanceCtx.Err() == nil {
					log.Printf("Submission mail maintenance: %v", err)
				}
				if err := examDocuments.DeliverSubmissionDecisionMail(maintenanceCtx, sender); err != nil && maintenanceCtx.Err() == nil {
					log.Printf("Submission decision mail maintenance: %v", err)
				}
			} else {
				err = identity.PurgeExpired(maintenanceCtx)
			}
			if err != nil && maintenanceCtx.Err() == nil {
				log.Printf("Account maintenance: %v", err)
			}
			select {
			case <-maintenanceCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return app, nil
}

// Read from the schema instead of only checking the connection pool. SQLite is
// required to serve the site; S3 and SMTP outages should not evict healthy pods.
func (a *application) ready(ctx context.Context) error {
	var tables int
	return a.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type = 'table'").Scan(&tables)
}

func (a *application) Close() error {
	if a.cancel != nil {
		a.cancel()
		<-a.done
	}
	var err error
	if a.local != nil {
		err = a.local.Close()
	}
	if a.db != nil {
		err = errors.Join(err, a.db.Close())
	}
	return err
}
