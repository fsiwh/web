package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/fachschaftinformatik/web/internal/content"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

var Berlin = func() *time.Location {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return zone
}()

func FormatUTC(value time.Time) string { return value.UTC().Format(time.RFC3339) }

func LocalTimestamp(value string) (string, error) {
	const layout = "2006-01-02T15:04"
	date, err := time.ParseInLocation(layout, value, Berlin)
	if err != nil {
		return "", err
	}
	if date.Format(layout) != value {
		return "", errors.New("local time does not exist")
	}
	if date.Add(time.Hour).Format(layout) == value || date.Add(-time.Hour).Format(layout) == value {
		return "", errors.New("local time is ambiguous")
	}
	return FormatUTC(date), nil
}

var (
	ErrNotFound  = errors.New("record not found")
	ErrForbidden = content.ErrForbidden
	ErrStorage   = errors.New("storage operation failed")
	ErrConflict  = errors.New("Die Einreichung wurde bereits geändert. Lade die Seite neu und prüfe den aktuellen Stand.")
)

type FieldError = content.FieldError
type ValidationError = content.ValidationError

type Store struct {
	Users        *Users
	Exams        *Exams
	Members      *Members
	Meetings     *Meetings
	Organization *OrganizationStore
	Posts        *Posts
	Media        *Media
	Events       *Events
}

func Open(ctx context.Context, db *sql.DB, blobs storage.Provider, domain string, domains DomainPolicy) (*Store, error) {
	members, err := OpenMembers(ctx, db)
	if err != nil {
		return nil, err
	}
	meetings, err := NewMeetings(db, blobs)
	if err != nil {
		return nil, err
	}
	org, err := NewOrganization(ctx, db)
	if err != nil {
		return nil, err
	}
	return &Store{
		Users:        NewUsers(db, domain, domains),
		Exams:        NewExams(db, blobs),
		Members:      members,
		Meetings:     meetings,
		Organization: org,
		Posts:        NewPosts(db),
		Media:        NewMedia(db, blobs),
		Events:       NewEvents(db, blobs),
	}, nil
}

func resolveIntID(ctx context.Context, db publicid.Querier, namespace, ref string) (int64, error) {
	if !publicid.Valid(ref) {
		return 0, ErrNotFound
	}
	internal, err := publicid.Resolve(ctx, db, namespace, ref)
	if err != nil {
		return 0, notFound(err)
	}
	id, err := strconv.ParseInt(internal, 10, 64)
	if err != nil {
		return 0, ErrNotFound
	}
	return id, nil
}

func resolveStringID(ctx context.Context, db publicid.Querier, namespace, ref string) (string, error) {
	internal, err := publicid.Resolve(ctx, db, namespace, ref)
	return internal, notFound(err)
}

func lookupID(ctx context.Context, db database.DBTX, namespace string, id int64) (string, error) {
	return publicid.Lookup(ctx, db, namespace, strconv.FormatInt(id, 10))
}

func ensureIntID(ctx context.Context, db publicid.Querier, namespace string, id int64) (string, error) {
	return publicid.Ensure(ctx, db, namespace, strconv.FormatInt(id, 10))
}

func mapNoRows(err, target error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return target
	}
	return err
}

func notFound(err error) error { return mapNoRows(err, ErrNotFound) }

func requireOneRow(n int64, err error) error {
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func isEditorial(role string) bool { return role == "admin" || role == "editor" }

func editorialRole(ctx context.Context, q *database.Queries, user int64) (string, error) {
	role, err := q.GetEditorialRole(ctx, user)
	return role, mapNoRows(err, ErrForbidden)
}

func requireEditorialRole(ctx context.Context, q *database.Queries, user int64) error {
	_, err := editorialRole(ctx, q, user)
	return err
}

func withTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx, *database.Queries) error) error {
	_, err := withTxVal(ctx, db, func(tx *sql.Tx, q *database.Queries) (struct{}, error) {
		return struct{}{}, fn(tx, q)
	})
	return err
}

func withTxVal[T any](ctx context.Context, db *sql.DB, fn func(*sql.Tx, *database.Queries) (T, error)) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	val, err := fn(tx, database.New(tx))
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(); err != nil {
		return zero, err
	}
	return val, nil
}

func pageBounds(page, size, total int) (int, int) {
	size = min(100, max(1, size))
	pages := max(1, (total+size-1)/size)
	return max(1, min(page, pages)), pages
}

func pageOffsetLimit(page, size, total int) (offset, limit int64) {
	size = min(100, max(1, size))
	page, _ = pageBounds(page, size, total)
	return int64((page - 1) * size), int64(size)
}

func paginateSlice[T any](items []T, number, size int) ([]T, int, bool) {
	pages := max(1, (len(items)+size-1)/size)
	if number < 1 || number > pages {
		return nil, pages, false
	}
	start := (number - 1) * size
	return items[start:min(start+size, len(items))], pages, true
}

func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func validEmail(v string, optional bool) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return optional
	}
	addr, err := mail.ParseAddress(v)
	return err == nil && addr.Address == v
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func nullInt64(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

func prepareRichBody(plain, rich string) (body, visible, format string) {
	if rich != "" {
		body = content.SanitizeRichText(rich)
		return body, content.RichTextVisible(body), "html"
	}
	return plain, plain, "plain"
}

func readRichBody(body, format string) string {
	if format == "html" {
		return content.SanitizeRichText(body)
	}
	return body
}

func sourceToken(key, prefix, suffix string) (string, bool) {
	token := strings.TrimSuffix(strings.TrimPrefix(key, prefix), suffix)
	if key != prefix+token+suffix {
		return "", false
	}
	if publicid.Valid(token) || storage.ValidObjectToken(token) {
		return token, true
	}
	n, err := strconv.ParseInt(token, 10, 64)
	return token, err == nil && n > 0 && strconv.FormatInt(n, 10) == token
}

func openImageObject(ctx context.Context, blobs storage.Provider, key, contentType string) (*storage.Object, error) {
	if blobs == nil {
		return nil, ErrStorage
	}
	object, err := blobs.GetObject(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStorage, err)
	}
	if object.Info.Size <= 0 {
		object.Close()
		return nil, ErrStorage
	}
	if contentType != "" {
		object.Info.ContentType = contentType
	}
	return object, nil
}

func deleteBlobBestEffort(ctx context.Context, db *sql.DB, del func(context.Context, string) error, key string) {
	if key == "" || del == nil {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := del(cleanupCtx, key); err != nil && db != nil {
		_ = enqueueBlobJob(cleanupCtx, database.New(db), key)
	}
}

func enqueueBlobJob(ctx context.Context, q *database.Queries, key string) error {
	payload, err := json.Marshal(struct {
		Key string `json:"key"`
	}{Key: key})
	if err != nil {
		return err
	}
	return q.EnqueueJob(ctx, database.EnqueueJobParams{
		Kind: "delete_blob", DedupeKey: &key, Payload: string(payload),
	})
}

func runBlobJobs(ctx context.Context, q *database.Queries, del func(context.Context, string) error) error {
	jobs, err := q.ListPendingBlobJobs(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, job := range jobs {
		if err := del(ctx, job.BlobKey); err != nil {
			failures = errors.Join(failures, err)
			if failErr := q.FailJob(ctx, database.FailJobParams{ID: job.ID, LastError: err.Error()}); failErr != nil {
				return errors.Join(failures, failErr)
			}
			continue
		}
		if err := q.CompleteJob(ctx, job.ID); err != nil {
			return err
		}
	}
	return failures
}
