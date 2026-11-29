package model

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
	"slices"
	"strconv"
	"time"

	"github.com/fachschaftinformatik/web/internal/content"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

type Document struct {
	Kind, File, Note, SHA256 string
	PublicID                 string
	Bytes                    int
	Sources                  []string
	Stored                   bool
}

type Meeting struct {
	Year, Number int
	Date         string
	Documents    []Document
}

const MaxPDFBytes = 8 << 20

type Publication struct {
	ID, Owner, Date, Kind, Filename string
	PublicID                        string
	Number                          int
	Data                            []byte
	Published                       bool
}

type Meetings struct {
	db      *sql.DB
	queries *database.Queries
	blobs   storage.Provider
}

func ValidatePublication(p Publication) map[string]string {
	errors := map[string]string{}
	date, err := time.Parse("2006-01-02", p.Date)
	if err != nil || date.Year() < 2000 || date.Year() > 2100 {
		errors["date"] = "Gib ein gültiges Sitzungsdatum zwischen 2000 und 2100 ein."
	}
	if p.Number < 1 || p.Number > 999 {
		errors["number"] = "Gib eine Sitzungsnummer zwischen 1 und 999 ein."
	}
	if p.Kind != "Einladung" && p.Kind != "Protokoll" {
		errors["kind"] = "Wähle Einladung zur Sitzung oder Sitzungsprotokoll aus."
	}
	if message := PDFError(p.Data); message != "" {
		errors["file"] = message
	}
	return errors
}

func PDFError(data []byte) string {
	if len(data) == 0 {
		return "Wähle eine Datei aus."
	}
	if len(data) > MaxPDFBytes {
		return "Die Datei darf höchstens 8 MB groß sein."
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.Contains(data, []byte("%%EOF")) {
		return "Die ausgewählte Datei muss im PDF-Format vorliegen."
	}
	return ""
}

func appendPublication(records []Meeting, p Publication, size int) []Meeting {
	date, _ := time.Parse("2006-01-02", p.Date)
	doc := Document{Kind: p.Kind, File: p.ID, PublicID: p.PublicID, Bytes: size, Stored: true}
	index := slices.IndexFunc(records, func(m Meeting) bool { return m.Date == p.Date && m.Number == p.Number })
	if index < 0 {
		records = append(records, Meeting{Year: date.Year(), Number: p.Number, Date: p.Date, Documents: []Document{doc}})
	} else {
		records[index].Documents = append(records[index].Documents, doc)
	}
	return records
}

func sortMeetings(records []Meeting) {
	slices.SortFunc(records, func(a, b Meeting) int {
		if a.Year != b.Year {
			return b.Year - a.Year
		}
		if a.Date != b.Date {
			if a.Date > b.Date {
				return -1
			}
			return 1
		}
		return b.Number - a.Number
	})
}

func NewMeetings(db *sql.DB, provider storage.Provider) (*Meetings, error) {
	if db == nil || provider == nil {
		return nil, errors.New("Datenbank und Dateispeicher fehlen.")
	}
	ctx := context.Background()
	queries := database.New(db)
	if err := queries.CheckMeetingPublications(ctx); err != nil {
		return nil, err
	}
	return &Meetings{db: db, queries: queries, blobs: provider}, nil
}

const operationTimeout = 30 * time.Second

func publicationOwnerID(owner string) (int64, bool) {
	id, err := strconv.ParseInt(owner, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == owner
}

func publicationPermission(ctx context.Context, queries *database.Queries, ownerID int64) error {
	_, err := queries.GetEditorialRole(ctx, ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return content.ErrForbidden
	}
	return err
}

func (s *Meetings) SaveContext(ctx context.Context, p Publication) (err error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	ownerID, validOwner := publicationOwnerID(p.Owner)
	if p.ID == "" || !validOwner || len(p.Data) > MaxPDFBytes {
		return errors.New("Der Entwurf konnte nicht gespeichert werden.")
	}
	if err := publicationPermission(ctx, s.queries, ownerID); err != nil {
		return err
	}
	previous, err := s.queries.GetMeetingPublication(ctx, p.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && (previous.Owner != p.Owner || previous.Published != 0) {
		return errors.New("Dieser Entwurf kann nicht geändert werden.")
	}
	hash := sha256.Sum256(p.Data)
	digest := hex.EncodeToString(hash[:])
	key := previous.BlobKey
	upload := key == "" || previous.Sha256 != digest
	if upload {
		key = "meetings/" + rand.Text()
	}
	committed := false
	var tx *sql.Tx
	defer func() {
		if !committed && upload {
			if tx != nil {
				tx.Rollback()
			}
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if cleanup := s.blobs.Delete(cleanupCtx, key); cleanup != nil {
				err = errors.Join(err, fmt.Errorf("Datei konnte nicht entfernt werden: %w", cleanup))
				queueErr := s.queries.QueueFailedMeetingUploadCleanup(cleanupCtx, key)
				err = errors.Join(err, queueErr)
			}
		}
	}()
	if upload {
		if err = s.blobs.Upload(ctx, key, bytes.NewReader(p.Data), int64(len(p.Data)), "application/pdf"); err != nil {
			return err
		}
	}
	// Recheck the blob key under the writer lock before replacing it.
	tx, err = s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	queries := s.queries.WithTx(tx)
	if err := queries.LockMeetingPublication(ctx, p.ID); err != nil {
		return err
	}
	if err := publicationPermission(ctx, queries, ownerID); err != nil {
		return err
	}
	current, err := queries.GetMeetingPublication(ctx, p.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && (current.Owner != p.Owner || current.Published != 0) {
		return errors.New("Dieser Entwurf kann nicht geändert werden.")
	}
	if current.BlobKey != previous.BlobKey {
		return errors.New("Der Entwurf wurde inzwischen geändert. Lade ihn erneut.")
	}
	if err := queries.SaveMeetingPublication(ctx, database.SaveMeetingPublicationParams{
		ID: p.ID, Owner: p.Owner, Date: p.Date, Number: int64(p.Number), Kind: p.Kind,
		Filename: p.Filename, BlobKey: key, Bytes: int64(len(p.Data)), Sha256: digest,
	}); err != nil {
		return err
	}
	if _, err = publicid.Ensure(ctx, tx, "publications", p.ID); err != nil {
		return err
	}
	if upload && previous.BlobKey != "" {
		if err := queries.QueueMeetingBlobCleanup(ctx, previous.BlobKey); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	_ = s.CleanupBlobs(ctx)
	return nil
}

func (s *Meetings) readPublication(ctx context.Context, id string) (Publication, bool, error) {
	row, err := s.queries.GetMeetingPublication(ctx, id)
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
	object, err := s.blobs.GetObject(ctx, row.BlobKey)
	if err != nil {
		return p, false, err
	}
	p.Data, err = io.ReadAll(io.LimitReader(object, MaxPDFBytes+1))
	err = errors.Join(err, object.Close())
	if err != nil {
		return p, false, err
	}
	hash := sha256.Sum256(p.Data)
	if int64(len(p.Data)) != row.Bytes || hex.EncodeToString(hash[:]) != row.Sha256 {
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
	ownerID, validOwner := publicationOwnerID(owner)
	if !validOwner {
		return content.ErrForbidden
	}
	if err := publicationPermission(ctx, s.queries, ownerID); err != nil {
		return err
	}
	publication := database.OwnsMeetingPublicationParams{ID: id, Owner: owner}
	owns, err := s.queries.OwnsMeetingPublication(ctx, publication)
	if err != nil {
		return err
	}
	if owns == 0 {
		return errors.New("Dieser Entwurf wurde nicht gefunden.")
	}
	p, ok, err := s.GetContext(ctx, id)
	if err != nil {
		return err
	}
	if !ok || p.Owner != owner {
		return errors.New("Dieser Entwurf wurde nicht gefunden.")
	}
	if len(ValidatePublication(p)) != 0 {
		return errors.New("Prüfe die Angaben und die Datei.")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	queries := s.queries.WithTx(tx)
	if err := queries.LockMeetingPublication(ctx, id); err != nil {
		return err
	}
	if err := publicationPermission(ctx, queries, ownerID); err != nil {
		return err
	}
	current, err := queries.GetMeetingPublication(ctx, id)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(p.Data)
	if current.Owner != owner || current.Date != p.Date || current.Number != int64(p.Number) || current.Kind != p.Kind || current.Filename != p.Filename || current.Bytes != int64(len(p.Data)) || current.Sha256 != hex.EncodeToString(hash[:]) {
		return errors.New("Der Entwurf wurde inzwischen geändert. Lade ihn erneut.")
	}
	if current.Published != 0 {
		return nil
	}
	date, _ := time.Parse("2006-01-02", p.Date)
	conflict := errors.New("Datum und Sitzungsnummer stimmen nicht mit der vorhandenen Sitzung überein.")
	existing, err := queries.GetPublishedMeetingDate(ctx, database.GetPublishedMeetingDateParams{Year: int64(date.Year()), Number: int64(p.Number)})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && existing != p.Date {
		return conflict
	}
	number, err := queries.GetPublishedMeetingNumber(ctx, p.Date)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && number != int64(p.Number) {
		return conflict
	}
	if err := queries.InsertPublishedMeeting(ctx, database.InsertPublishedMeetingParams{Year: int64(date.Year()), Number: int64(p.Number), Date: p.Date}); err != nil {
		return err
	}
	if err := queries.PublishMeetingPublication(ctx, database.PublishMeetingPublicationParams{ID: id, Owner: owner}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Meetings) AllContext(ctx context.Context) ([]Meeting, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	var records []Meeting
	rows, err := s.queries.ListPublishedMeetingPublications(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		id, err := publicid.Ensure(ctx, s.db, "publications", row.ID)
		if err != nil {
			return nil, err
		}
		p := Publication{ID: row.ID, PublicID: id, Date: row.Date, Number: int(row.Number), Kind: row.Kind}
		records = appendPublication(records, p, int(row.Bytes))
	}
	sortMeetings(records)
	return records, nil
}

func (s *Meetings) CleanupBlobs(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	keys, err := s.queries.ListMeetingBlobCleanup(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, key := range keys {
		if err := s.blobs.Delete(ctx, key); err != nil {
			failures = errors.Join(failures, err)
			if err := s.queries.RecordMeetingBlobCleanupFailure(ctx, key); err != nil {
				return errors.Join(failures, err)
			}
			continue
		}
		if err := s.queries.DeleteMeetingBlobCleanup(ctx, key); err != nil {
			return err
		}
	}
	return failures
}
