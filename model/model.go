package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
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
	internal, err := publicid.Resolve(ctx, db, namespace, ref)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(internal, 10, 64)
	if err != nil {
		return 0, ErrNotFound
	}
	return id, nil
}

func resolveStringID(ctx context.Context, db publicid.Querier, namespace, ref string) (string, error) {
	internal, err := publicid.Resolve(ctx, db, namespace, ref)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return internal, err
}

func lookupID(ctx context.Context, db database.DBTX, namespace string, id int64) (string, error) {
	return publicid.Lookup(ctx, db, namespace, strconv.FormatInt(id, 10))
}

func requireEditorialRole(ctx context.Context, q *database.Queries, user int64) error {
	_, err := q.GetEditorialRole(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func withTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx, *database.Queries) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx, database.New(tx)); err != nil {
		return err
	}
	return tx.Commit()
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
