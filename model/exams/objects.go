package exams

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/model/meetings"
	objectstore "github.com/fachschaftinformatik/web/storage"
)

const storageOperationTimeout = 30 * time.Second

type stagedObject struct {
	checksum, key string
	size          int64
	existing      bool
}

func (s *Service) discardStaged(ctx context.Context, storage writableStorage, attempts []string, err error) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, key := range attempts {
		if cleanupErr := storage.Delete(cleanup, key); cleanupErr != nil {
			queueErr := database.New(s.db).ExamQueueObjectCleanup(cleanup, key)
			err = errors.Join(errors.Join(err, fmt.Errorf("remove uncommitted object: %w", cleanupErr)), queueErr)
		}
	}
	return err
}

func retireObjects(ctx context.Context, tx *sql.Tx) error {
	queries := database.New(tx)
	if err := queries.ExamQueueRetiredObjects(ctx); err != nil {
		return err
	}
	if err := queries.ExamQueueRetiredLegacyObjects(ctx); err != nil {
		return err
	}
	return queries.ExamRemoveRetiredObjects(ctx)
}

func (s *Service) cleanupReplaced(ctx context.Context, label string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.CleanupBlobs(cleanup); err != nil {
		log.Printf("Remove replaced %s object: %v", label, err)
	}
}

func stageObject(ctx context.Context, db database.DBTX, storage writableStorage, value []byte, attempts *[]string) (stagedObject, error) {
	digest := sha256.Sum256(value)
	checksum := hex.EncodeToString(digest[:])
	stored, err := database.New(db).ExamObject(ctx, checksum)
	if err == nil {
		object, err := storage.GetObject(ctx, stored.BlobKey)
		if err != nil {
			return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, err)
		}
		hash := sha256.New()
		n, readErr := io.Copy(hash, io.LimitReader(object, meetings.MaxPDFBytes+1))
		readErr = errors.Join(readErr, object.Close())
		if readErr != nil {
			return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, readErr)
		}
		if n != int64(len(value)) || stored.Nbytes != n || hex.EncodeToString(hash.Sum(nil)) != checksum {
			return stagedObject{}, fmt.Errorf("%w: Prüfsumme der vorhandenen Datei stimmt nicht überein", ErrStorage)
		}
		return stagedObject{checksum: checksum, key: stored.BlobKey, size: stored.Nbytes, existing: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return stagedObject{}, err
	}
	key := "archive/objects/" + checksum + "/" + rand.Text() + ".pdf"
	*attempts = append(*attempts, key)
	if err := storage.Upload(ctx, key, bytes.NewReader(value), int64(len(value)), "application/pdf"); err != nil {
		return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	return stagedObject{checksum: checksum, key: key, size: int64(len(value))}, nil
}

func (o stagedObject) attach(ctx context.Context, tx *sql.Tx) (string, error) {
	queries := database.New(tx)
	if o.existing {
		stored, err := queries.ExamObject(ctx, o.checksum)
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrConflict
		}
		if err != nil {
			return "", err
		}
		if stored.BlobKey != o.key || stored.Nbytes != o.size {
			return "", ErrConflict
		}
	} else {
		n, err := queries.ExamAttachObject(ctx, database.ExamAttachObjectParams{Checksum: o.checksum, BlobKey: o.key, Nbytes: o.size})
		if err != nil {
			return "", err
		}
		if n != 1 {
			return "", ErrConflict
		}
	}
	return o.checksum, nil
}

func (s *Service) CleanupBlobs(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, storageOperationTimeout)
	defer cancel()
	storage, ok := s.storage.(writableStorage)
	if !ok {
		return nil
	}
	queries := database.New(s.db)
	keys, err := queries.ExamObjectCleanupBatch(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, key := range keys {
		if err := storage.Delete(ctx, key); err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if err := queries.ExamRemoveObjectCleanup(ctx, key); err != nil {
			return err
		}
	}
	copies, err := queries.ExamLegacyObjectBatch(ctx)
	if err != nil {
		return err
	}
	for _, copy := range copies {
		if err := verifyStoredObject(ctx, storage, copy.Target, copy.Checksum, copy.Nbytes); err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if err := verifyStoredObject(ctx, storage, copy.BlobKey, copy.Checksum, copy.Nbytes); err != nil && !errors.Is(err, objectstore.ErrNotFound) {
			failures = errors.Join(failures, err)
			continue
		}
		active, err := queries.ExamObjectStillActive(ctx, database.ExamObjectStillActiveParams{Checksum: copy.Checksum, BlobKey: copy.Target})
		if err != nil {
			return err
		}
		if active == 0 {
			continue
		}
		if err := storage.Delete(ctx, copy.BlobKey); err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if err := queries.ExamRemoveLegacyObject(ctx, copy.BlobKey); err != nil {
			return err
		}
	}
	return failures
}

func verifyStoredObject(ctx context.Context, storage Storage, key, checksum string, size int64) error {
	object, err := storage.GetObject(ctx, key)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(object, size+1))
	err = errors.Join(err, object.Close())
	if err != nil {
		return err
	}
	if n != size || hex.EncodeToString(hash.Sum(nil)) != checksum {
		return fmt.Errorf("%w: checksum or size mismatch for %s", ErrStorage, key)
	}
	return nil
}
