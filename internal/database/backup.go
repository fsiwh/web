package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"modernc.org/sqlite"
)

// Backup captures committed WAL data in a standalone SQLite file. The caller
// must supply a trusted destination directory and a fresh destination name.
// The source is opened read-only, and an existing destination is never overwritten.
func Backup(ctx context.Context, source, destination string) error {
	path, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("open backup source: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("backup source must be a nonempty SQLite file")
	}
	db, err := openSnapshot(path)
	if err != nil {
		return err
	}
	defer db.Close()
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	parent := filepath.Dir(destination)
	scratch, err := os.MkdirTemp(parent, ".sqlite-backup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	file, err := os.OpenFile(filepath.Join(scratch, "snapshot.db"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	// The Online Backup API preserves rowids as well as committed WAL data.
	if err := copySnapshot(ctx, db, file.Name()); err != nil {
		return fmt.Errorf("snapshot SQLite: %w", err)
	}
	// A source in WAL mode can yield a destination whose header is in WAL
	// mode. Finalize it as a standalone file before verifying and publishing.
	if err := sealSnapshot(ctx, file.Name()); err != nil {
		return fmt.Errorf("finalize SQLite snapshot: %w", err)
	}
	if err := verifySnapshot(ctx, file.Name()); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync SQLite snapshot: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(destination + suffix); err == nil {
			return fmt.Errorf("backup destination has an existing SQLite sidecar: %s", suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check backup destination: %w", err)
		}
	}
	if err := os.Link(file.Name(), destination); err != nil {
		return fmt.Errorf("publish SQLite snapshot: %w", err)
	}
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("snapshot published, but could not sync destination directory; durability unconfirmed: %w", err)
	}
	return nil
}

func sealSnapshot(ctx context.Context, path string) error {
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=synchronous%28FULL%29"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	var mode string
	err = db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode)
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	if mode != "delete" {
		return fmt.Errorf("expected DELETE journal mode, got %q", mode)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); err == nil {
			return fmt.Errorf("snapshot still has SQLite sidecar %s", suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func copySnapshot(ctx context.Context, db *sql.DB, path string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driver any) (err error) {
		source, ok := driver.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite driver does not support online backup")
		}
		snapshot, err := source.NewBackup(path)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, snapshot.Finish()) }()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			more, err := snapshot.Step(128)
			if err != nil || !more {
				return err
			}
		}
	})
}

func openSnapshot(path string) (*sql.DB, error) {
	// Escape filenames rather than letting user-controlled path characters become URI options.
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout%285000%29"}
	return sql.Open("sqlite", uri.String())
}

func verifySnapshot(ctx context.Context, path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	db, err := openSnapshot(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return fmt.Errorf("verify snapshot integrity: %w", err)
	}
	if result != "ok" {
		return errors.New("snapshot integrity check failed")
	}
	var violations bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_foreign_key_check)").Scan(&violations); err != nil {
		return fmt.Errorf("verify snapshot foreign keys: %w", err)
	}
	if violations {
		return errors.New("snapshot contains foreign-key violations")
	}
	return nil
}
