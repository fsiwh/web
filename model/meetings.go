package model

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

const (
	MaxPDFBytes      = 8 << 20
	operationTimeout = 30 * time.Second
)

type Document struct {
	Kind, File, Note, SHA256, PublicID string
	Bytes                              int
	Sources                            []string
	Stored                             bool
}

type Meeting struct {
	Year, Number int
	Date         string
	Documents    []Document
}

type Publication struct {
	ID, Owner, Date, Kind, Filename, PublicID string
	Number                                    int
	Data                                      []byte
	Published                                 bool
}

type Meetings struct {
	db      *sql.DB
	queries *database.Queries
	blobs   storage.Provider
}

func ValidatePublication(p Publication) map[string]string {
	errs := map[string]string{}
	if date, err := time.Parse("2006-01-02", p.Date); err != nil || date.Year() < 2000 || date.Year() > 2100 {
		errs["date"] = "Gib ein gültiges Sitzungsdatum zwischen 2000 und 2100 ein."
	}
	if p.Number < 1 || p.Number > 999 {
		errs["number"] = "Gib eine Sitzungsnummer zwischen 1 und 999 ein."
	}
	if p.Kind != "Einladung" && p.Kind != "Protokoll" {
		errs["kind"] = "Wähle Einladung zur Sitzung oder Sitzungsprotokoll aus."
	}
	if msg := PDFError(p.Data); msg != "" {
		errs["file"] = msg
	}
	return errs
}

func PDFError(data []byte) string {
	switch {
	case len(data) == 0:
		return "Wähle eine Datei aus."
	case len(data) > MaxPDFBytes:
		return "Die Datei darf höchstens 8 MB groß sein."
	case !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.Contains(data, []byte("%%EOF")):
		return "Die ausgewählte Datei muss im PDF-Format vorliegen."
	default:
		return ""
	}
}

func NewMeetings(db *sql.DB, provider storage.Provider) (*Meetings, error) {
	if db == nil || provider == nil {
		return nil, errors.New("Datenbank und Dateispeicher fehlen.")
	}
	q := database.New(db)
	if err := q.CheckMeetings(context.Background()); err != nil {
		return nil, err
	}
	return &Meetings{db: db, queries: q, blobs: provider}, nil
}

func publicationOwnerID(owner string) (int64, bool) {
	id, err := strconv.ParseInt(owner, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == owner
}

func getEditableMeeting(ctx context.Context, q *database.Queries, id, owner string) (database.Meeting, error) {
	row, err := q.GetMeeting(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return database.Meeting{}, nil
	}
	if err != nil {
		return database.Meeting{}, err
	}
	if row.Owner != owner || row.Published != 0 {
		return database.Meeting{}, errors.New("Dieser Entwurf kann nicht geändert werden.")
	}
	return row, nil
}

func (s *Meetings) SaveContext(ctx context.Context, p Publication) (err error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	ownerID, ok := publicationOwnerID(p.Owner)
	if p.ID == "" || !ok || len(p.Data) > MaxPDFBytes {
		return errors.New("Der Entwurf konnte nicht gespeichert werden.")
	}
	if err := requireEditorialRole(ctx, s.queries, ownerID); err != nil {
		return err
	}
	previous, err := getEditableMeeting(ctx, s.queries, p.ID, p.Owner)
	if err != nil {
		return err
	}
	digest := sha256Hex(p.Data)
	key := previous.BlobKey
	upload := key == "" || previous.Sha256 != digest
	if upload {
		key = "meetings/" + rand.Text()
	}
	committed := false
	defer func() {
		if !committed && upload {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if cleanup := s.blobs.Delete(cleanupCtx, key); cleanup != nil {
				err = errors.Join(err, fmt.Errorf("Datei konnte nicht entfernt werden: %w", cleanup), enqueueBlobJob(cleanupCtx, s.queries, key))
			}
		}
	}()
	if upload {
		if err = s.blobs.Upload(ctx, key, bytes.NewReader(p.Data), int64(len(p.Data)), "application/pdf"); err != nil {
			return err
		}
	}
	if err = withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if err := q.LockMeeting(ctx, p.ID); err != nil {
			return err
		}
		if err := requireEditorialRole(ctx, q, ownerID); err != nil {
			return err
		}
		current, err := getEditableMeeting(ctx, q, p.ID, p.Owner)
		if err != nil {
			return err
		}
		if current.BlobKey != previous.BlobKey {
			return errors.New("Der Entwurf wurde inzwischen geändert. Lade ihn erneut.")
		}
		if err := q.SaveMeeting(ctx, database.SaveMeetingParams{
			ID: p.ID, Owner: p.Owner, Date: p.Date, Number: int64(p.Number), Kind: p.Kind,
			Filename: p.Filename, BlobKey: key, Bytes: int64(len(p.Data)), Sha256: digest,
		}); err != nil {
			return err
		}
		if _, err := publicid.Ensure(ctx, tx, "publications", p.ID); err != nil {
			return err
		}
		if upload && previous.BlobKey != "" {
			return enqueueBlobJob(ctx, q, previous.BlobKey)
		}
		return nil
	}); err != nil {
		return err
	}
	committed = true
	_ = s.CleanupBlobs(ctx)
	return nil
}

func (s *Meetings) readPublication(ctx context.Context, id string) (Publication, bool, error) {
	row, err := s.queries.GetMeeting(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Publication{}, false, nil
	}
	if err != nil {
		return Publication{}, false, err
	}
	p := Publication{
		ID: row.ID, Owner: row.Owner, Date: row.Date, Number: int(row.Number), Kind: row.Kind,
		Filename: row.Filename, Published: row.Published != 0,
	}
	obj, err := s.blobs.GetObject(ctx, row.BlobKey)
	if err != nil {
		return p, false, err
	}
	p.Data, err = io.ReadAll(io.LimitReader(obj, MaxPDFBytes+1))
	if err = errors.Join(err, obj.Close()); err != nil {
		return p, false, err
	}
	if int64(len(p.Data)) != row.Bytes || sha256Hex(p.Data) != row.Sha256 {
		return p, false, errors.New("Die gespeicherte Datei ist beschädigt.")
	}
	return p, true, nil
}

func (s *Meetings) GetContext(ctx context.Context, id string) (Publication, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	p, ok, err := s.readPublication(ctx, id)
	if err != nil && ctx.Err() == nil {
		p, ok, err = s.readPublication(ctx, id)
	}
	if err == nil && ok {
		p.PublicID, err = publicid.Ensure(ctx, s.db, "publications", p.ID)
	}
	return p, ok, err
}

func (s *Meetings) ResolvePublicID(ctx context.Context, value string) (string, error) {
	if !publicid.Valid(value) {
		return "", sql.ErrNoRows
	}
	return publicid.Resolve(ctx, s.db, "publications", value)
}

func (s *Meetings) PublicID(ctx context.Context, internal string) (string, error) {
	return publicid.Lookup(ctx, s.db, "publications", internal)
}

func (s *Meetings) PublishContext(ctx context.Context, id, owner string) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	ownerID, ok := publicationOwnerID(owner)
	if !ok {
		return ErrForbidden
	}
	if err := requireEditorialRole(ctx, s.queries, ownerID); err != nil {
		return err
	}
	owns, err := s.queries.OwnsMeeting(ctx, database.OwnsMeetingParams{ID: id, Owner: owner})
	if err != nil {
		return err
	}
	if owns == 0 {
		return errors.New("Dieser Entwurf wurde nicht gefunden.")
	}
	p, found, err := s.GetContext(ctx, id)
	if err != nil {
		return err
	}
	if !found || p.Owner != owner {
		return errors.New("Dieser Entwurf wurde nicht gefunden.")
	}
	if len(ValidatePublication(p)) != 0 {
		return errors.New("Prüfe die Angaben und die Datei.")
	}
	return withTx(ctx, s.db, func(_ *sql.Tx, q *database.Queries) error {
		if err := q.LockMeeting(ctx, id); err != nil {
			return err
		}
		if err := requireEditorialRole(ctx, q, ownerID); err != nil {
			return err
		}
		cur, err := q.GetMeeting(ctx, id)
		if err != nil {
			return err
		}
		if cur.Owner != owner || cur.Date != p.Date || cur.Number != int64(p.Number) || cur.Kind != p.Kind ||
			cur.Filename != p.Filename || cur.Bytes != int64(len(p.Data)) || cur.Sha256 != sha256Hex(p.Data) {
			return errors.New("Der Entwurf wurde inzwischen geändert. Lade ihn erneut.")
		}
		if cur.Published != 0 {
			return nil
		}
		date, _ := time.Parse("2006-01-02", p.Date)
		conflict := errors.New("Datum und Sitzungsnummer stimmen nicht mit der vorhandenen Sitzung überein.")
		if existing, err := q.GetMeetingDate(ctx, database.GetMeetingDateParams{Year: int64(date.Year()), Number: int64(p.Number)}); err == nil && existing != p.Date {
			return conflict
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if num, err := q.GetMeetingNumber(ctx, p.Date); err == nil && num != int64(p.Number) {
			return conflict
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := q.InsertMeetingDate(ctx, database.InsertMeetingDateParams{Year: int64(date.Year()), Number: int64(p.Number), Date: p.Date}); err != nil {
			return err
		}
		return q.PublishMeeting(ctx, database.PublishMeetingParams{ID: id, Owner: owner})
	})
}

func (s *Meetings) AllContext(ctx context.Context) ([]Meeting, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	rows, err := s.queries.ListPublishedMeetings(ctx)
	if err != nil {
		return nil, err
	}
	var records []Meeting
	for _, row := range rows {
		id, err := publicid.Ensure(ctx, s.db, "publications", row.ID)
		if err != nil {
			return nil, err
		}
		doc := Document{Kind: row.Kind, File: row.ID, PublicID: id, Bytes: int(row.Bytes), Stored: true}
		if i := slices.IndexFunc(records, func(m Meeting) bool { return m.Date == row.Date && m.Number == int(row.Number) }); i >= 0 {
			records[i].Documents = append(records[i].Documents, doc)
		} else {
			date, _ := time.Parse("2006-01-02", row.Date)
			records = append(records, Meeting{Year: date.Year(), Number: int(row.Number), Date: row.Date, Documents: []Document{doc}})
		}
	}
	slices.SortFunc(records, func(a, b Meeting) int {
		return cmp.Or(cmp.Compare(b.Year, a.Year), cmp.Compare(b.Date, a.Date), cmp.Compare(b.Number, a.Number))
	})
	return records, nil
}

func (s *Meetings) CleanupBlobs(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	return runBlobJobs(ctx, s.queries, s.blobs.Delete)
}
