package events

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/content"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/datetime"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/storage"
)

var ErrNotFound = errors.New("event not found")

var ErrForbidden = content.ErrForbidden

type ValidationError = content.ValidationError

type FieldError = content.FieldError

type Service struct {
	db      *sql.DB
	q       *database.Queries
	storage storage.Provider
}

func NewService(db *sql.DB, storage storage.Provider) *Service {
	return &Service{db: db, q: database.New(db), storage: storage}
}

type Event struct {
	InternalID, LegacyPostPublicID, AlbumPublicID, AlbumCoverPublicID  string
	ID, Title, Body, BodyFormat, EventDate, Location, Created, Updated string
	CoverKey, CoverAlt                                                 string
	CoverWidth, CoverHeight                                            int
	LegacyPostID                                                       sql.NullInt64
	SourceURL, SourcePublishedAt, SourceStatus                         string
	AlbumID                                                            sql.NullInt64 `json:"GalleryAlbumID"`
	AlbumCoverID                                                       sql.NullInt64 `json:"GalleryCoverID"`
}

type Draft struct{ Title, Body, Date, Time, Location string }

func (d Draft) Validate() []FieldError {
	return append(content.ValidateText(d.Title, d.Body), content.ValidateSchedule(d.Date, d.Time)...)
}

func eventFromRow(row database.CalendarEvent, albumHasPhotos bool) Event {
	e := Event{
		InternalID: strconv.FormatInt(row.ID, 10), Title: row.Title, Body: row.Body, BodyFormat: row.BodyFormat,
		EventDate: row.EventDate, Location: row.Location, Created: row.CreatedAt, Updated: row.UpdatedAt,
		CoverKey: row.CoverKey, CoverAlt: row.CoverAlt, CoverWidth: int(row.CoverWidth), CoverHeight: int(row.CoverHeight),
		SourceURL: row.SourceUrl, SourcePublishedAt: row.SourcePublishedAt, SourceStatus: row.SourceStatus,
	}
	if row.LegacyPostID != nil {
		e.LegacyPostID = sql.NullInt64{Int64: *row.LegacyPostID, Valid: true}
	}
	if albumHasPhotos && row.GalleryAlbumID != nil {
		e.AlbumID = sql.NullInt64{Int64: *row.GalleryAlbumID, Valid: true}
	}
	if row.GalleryCoverID != nil {
		e.AlbumCoverID = sql.NullInt64{Int64: *row.GalleryCoverID, Valid: true}
	}
	if e.BodyFormat == "html" {
		e.Body = content.SanitizeRichText(e.Body)
	}
	return e
}

func (s *Service) readEvent(ctx context.Context, row database.GetCalendarEventRow, err error) (Event, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, err
	}
	e := eventFromRow(row.CalendarEvent, row.AlbumHasPhotos != 0)
	err = s.references(ctx, &e)
	return e, err
}

func (s *Service) Lookup(ctx context.Context, event string) (Event, error) {
	internal, err := resolve(ctx, s.db, "events", event)
	if err != nil {
		return Event{}, err
	}
	row, err := s.q.GetCalendarEvent(ctx, internal)
	return s.readEvent(ctx, row, err)
}

func (s *Service) ForPost(ctx context.Context, post string) (Event, error) {
	internal, err := resolve(ctx, s.db, "posts", post)
	if err != nil {
		return Event{}, err
	}
	row, err := s.q.GetCalendarEventForPost(ctx, &internal)
	return s.readEvent(ctx, database.GetCalendarEventRow(row), err)
}

func (e Event) SortDate() string {
	if e.EventDate != "" {
		return e.EventDate
	}
	return e.SourcePublishedAt
}

func (s *Service) Save(ctx context.Context, user int64, event string, d Draft, rich string, cover *CoverUpload) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	if err := permission(ctx, q, user); err != nil {
		return "", err
	}
	var eventID int64
	var lockID *int64
	var current database.GetCalendarEventCoverRow
	if event != "" {
		eventID, err = resolve(ctx, tx, "events", event)
		if err != nil {
			return "", err
		}
		lockID = &eventID
		current, err = q.GetCalendarEventCover(ctx, eventID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		if err != nil {
			return "", err
		}
	}
	body, format := d.Body, "plain"
	if rich != "" {
		body, format = content.SanitizeRichText(rich), "html"
		d.Body = content.RichTextVisible(body)
	}
	if fields := d.Validate(); len(fields) > 0 {
		return "", &ValidationError{Fields: fields}
	}
	if err := tx.Rollback(); err != nil {
		return "", err
	}
	oldKey := current.CoverKey
	coverKey, coverAlt, width, height := oldKey, current.CoverAlt, current.CoverWidth, current.CoverHeight
	newKey := ""
	committed := false
	defer func() {
		if !committed && newKey != "" {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = s.storage.Delete(cleanup, newKey)
		}
	}()
	if cover != nil {
		if cover.Remove && len(cover.Data) > 0 {
			return "", &ValidationError{Fields: []FieldError{{Field: "cover", Message: "Wähle entweder ein neues Titelbild oder entferne das bisherige."}}}
		}
		if cover.Remove {
			coverKey, coverAlt, width, height = "", "", 0, 0
		}
		if len(cover.Data) > 0 {
			if strings.TrimSpace(cover.Alt) == "" || utf8.RuneCountInString(cover.Alt) > 500 {
				return "", &ValidationError{Fields: []FieldError{{Field: "cover_alt", Message: "Beschreibe das Titelbild mit höchstens 500 Zeichen."}}}
			}
			photo, w, h, err := prepareCover(cover.Data)
			if err != nil {
				return "", err
			}
			if s.storage == nil {
				return "", ErrCoverStorage
			}
			newKey = "calendar/covers/" + publicid.New() + ".jpg"
			if err := s.storage.Upload(ctx, newKey, bytes.NewReader(photo), int64(len(photo)), "image/jpeg"); err != nil {
				return "", ErrCoverStorage
			}
			coverKey, width, height = newKey, int64(w), int64(h)
		}
		if coverKey != "" && !cover.Remove {
			if strings.TrimSpace(cover.Alt) == "" || utf8.RuneCountInString(cover.Alt) > 500 {
				return "", &ValidationError{Fields: []FieldError{{Field: "cover_alt", Message: "Beschreibe das Titelbild mit höchstens 500 Zeichen."}}}
			}
			coverAlt = strings.TrimSpace(cover.Alt)
		}
	}
	date, err := schedule(d)
	if err != nil {
		return "", err
	}
	tx, err = s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q = s.q.WithTx(tx)
	if err := q.LockCalendarEventWriter(ctx, lockID); err != nil {
		return "", err
	}
	if err := permission(ctx, q, user); err != nil {
		return "", err
	}
	if event != "" {
		current, err := q.GetCalendarEventCover(ctx, eventID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		} else if err != nil {
			return "", err
		}
		if current.CoverKey != oldKey {
			return "", errors.New("Der Termin wurde inzwischen geändert. Lade ihn erneut.")
		}
	}
	title, location := strings.TrimSpace(d.Title), strings.TrimSpace(d.Location)
	if event == "" {
		eventID, err = publicid.NextInteger(ctx, tx, "events")
		if err != nil {
			return "", err
		}
		err = q.CreateCalendarEvent(ctx, database.CreateCalendarEventParams{
			ID: eventID, Title: title, Body: body, BodyFormat: format, EventDate: date, Location: location, UserID: user,
			CoverKey: coverKey, CoverAlt: coverAlt, CoverWidth: width, CoverHeight: height,
		})
	} else {
		err = q.UpdateCalendarEvent(ctx, database.UpdateCalendarEventParams{
			ID: eventID, Title: title, Body: body, BodyFormat: format, EventDate: date, Location: location,
			CoverKey: coverKey, CoverAlt: coverAlt, CoverWidth: width, CoverHeight: height,
		})
	}
	if err != nil {
		return "", err
	}
	if oldKey != coverKey {
		if err = q.ClearCalendarEventGalleryCover(ctx, eventID); err != nil {
			return "", err
		}
	}
	ref, err := publicid.Ensure(ctx, tx, "events", strconv.FormatInt(eventID, 10))
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	committed = true
	audit.Content(ctx, "content.event_saved", title, urls.Event(ref))
	if validCoverKey(oldKey) && oldKey != coverKey && s.storage != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = s.storage.Delete(cleanup, oldKey)
	}
	return ref, nil
}

func (s *Service) FindPage(ctx context.Context, now time.Time, page, size int, upcomingOnly bool) ([]Event, int, error) {
	now = now.In(datetime.Berlin)
	today := now.Format("2006-01-02")
	midnight := datetime.FormatUTC(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, datetime.Berlin))
	count, err := s.q.CountCalendarEvents(ctx, database.CountCalendarEventsParams{UpcomingOnly: upcomingOnly, Today: today, Midnight: midnight})
	if err != nil {
		return nil, 0, err
	}
	total := int(count)
	size = min(100, max(1, size))
	page = max(1, min(page, max(1, (total+size-1)/size)))
	rows, err := s.q.ListCalendarEvents(ctx, database.ListCalendarEventsParams{
		UpcomingOnly: upcomingOnly, Today: today, Midnight: midnight, PageSize: int64(size), PageOffset: int64((page - 1) * size),
	})
	if err != nil {
		return nil, 0, err
	}
	var result []Event
	for _, row := range rows {
		e := eventFromRow(row.CalendarEvent, row.AlbumHasPhotos != 0)
		if err := s.references(ctx, &e); err != nil {
			return nil, 0, err
		}
		result = append(result, e)
	}
	return result, total, nil
}

func Group(records []Event, now time.Time) (upcoming, past []Event) {
	now = now.In(datetime.Berlin)
	for _, event := range records {
		date := event.SortDate()
		if stamp, err := time.Parse(time.RFC3339, date); err == nil {
			date = stamp.In(datetime.Berlin).Format(time.DateOnly)
		}
		if event.SourceStatus == "cancelled" || len(date) >= 10 && date[:10] < now.Format("2006-01-02") {
			past = append(past, event)
		} else {
			upcoming = append(upcoming, event)
		}
	}
	sort.SliceStable(upcoming, func(i, j int) bool {
		a, b := upcoming[i].SortDate(), upcoming[j].SortDate()
		if a == "" {
			return false
		}
		if b == "" {
			return true
		}
		return a < b
	})
	sort.SliceStable(past, func(i, j int) bool { return past[i].SortDate() > past[j].SortDate() })
	return upcoming, past
}
