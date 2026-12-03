package model

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/content"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/storage"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const MaxCoverBytes = 6 << 20

type CoverUpload struct {
	Data   []byte
	Alt    string
	Remove bool
}

type Events struct {
	db      *sql.DB
	q       *database.Queries
	storage storage.Provider
}

func NewEvents(db *sql.DB, storage storage.Provider) *Events {
	return &Events{db: db, q: database.New(db), storage: storage}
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

func (e Event) SortDate() string {
	if e.EventDate != "" {
		return e.EventDate
	}
	return e.SourcePublishedAt
}

type EventDraft struct{ Title, Body, Date, Time, Location string }

func (d EventDraft) Validate() []FieldError {
	return append(content.ValidateText(d.Title, d.Body), content.ValidateSchedule(d.Date, d.Time)...)
}

func eventFromRow(row database.Event, albumHasPhotos bool) Event {
	e := Event{
		InternalID: strconv.FormatInt(row.ID, 10), Title: row.Title, Body: readRichBody(row.Body, row.BodyFormat), BodyFormat: row.BodyFormat,
		EventDate: row.EventDate, Location: row.Location, Created: row.CreatedAt, Updated: row.UpdatedAt,
		CoverKey: row.CoverKey, CoverAlt: row.CoverAlt, CoverWidth: int(row.CoverWidth), CoverHeight: int(row.CoverHeight),
		LegacyPostID: nullInt64(row.LegacyPostID), AlbumCoverID: nullInt64(row.GalleryCoverID),
		SourceURL: row.SourceUrl, SourcePublishedAt: row.SourcePublishedAt, SourceStatus: row.SourceStatus,
	}
	if albumHasPhotos {
		e.AlbumID = nullInt64(row.GalleryAlbumID)
	}
	return e
}

func (s *Events) readEvent(ctx context.Context, row database.GetEventRow, err error) (Event, error) {
	if err != nil {
		return Event{}, notFound(err)
	}
	e := eventFromRow(row.Event, row.AlbumHasPhotos != 0)
	return e, s.references(ctx, &e)
}

func (s *Events) Lookup(ctx context.Context, event string) (Event, error) {
	internal, err := resolveIntID(ctx, s.db, "events", event)
	if err != nil {
		return Event{}, err
	}
	row, err := s.q.GetEvent(ctx, internal)
	return s.readEvent(ctx, row, err)
}

func (s *Events) ForPost(ctx context.Context, post string) (Event, error) {
	internal, err := resolveIntID(ctx, s.db, "posts", post)
	if err != nil {
		return Event{}, err
	}
	row, err := s.q.GetEventByPost(ctx, &internal)
	return s.readEvent(ctx, database.GetEventRow(row), err)
}

func (s *Events) CanPublish(ctx context.Context, user int64) error {
	return requireEditorialRole(ctx, s.q, user)
}

func (s *Events) Save(ctx context.Context, user int64, event string, d EventDraft, rich string, cover *CoverUpload) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := requireEditorialRole(ctx, s.q, user); err != nil {
		return "", err
	}
	var eventID int64
	var lockID *int64
	var current database.GetEventCoverRow
	if event != "" {
		var err error
		if eventID, err = resolveIntID(ctx, s.db, "events", event); err != nil {
			return "", err
		}
		lockID = &eventID
		if current, err = s.q.GetEventCover(ctx, eventID); err != nil {
			return "", notFound(err)
		}
	}
	body, visible, format := prepareRichBody(d.Body, rich)
	d.Body = visible
	if fields := d.Validate(); len(fields) > 0 {
		return "", &ValidationError{Fields: fields}
	}
	date, err := schedule(d)
	if err != nil {
		return "", err
	}
	oldKey := current.CoverKey
	coverKey, coverAlt, width, height := oldKey, current.CoverAlt, current.CoverWidth, current.CoverHeight
	newKey := ""
	committed := false
	defer func() {
		if !committed && newKey != "" && s.storage != nil {
			deleteBlobBestEffort(ctx, nil, s.storage.Delete, newKey)
		}
	}()
	if cover != nil {
		if cover.Remove && len(cover.Data) > 0 {
			return "", &ValidationError{Fields: []FieldError{{Field: "cover", Message: "Wähle entweder ein neues Titelbild oder entferne das bisherige."}}}
		}
		if cover.Remove {
			coverKey, coverAlt, width, height = "", "", 0, 0
		}
		if (len(cover.Data) > 0 || coverKey != "") && !cover.Remove {
			if strings.TrimSpace(cover.Alt) == "" || utf8.RuneCountInString(cover.Alt) > 500 {
				return "", &ValidationError{Fields: []FieldError{{Field: "cover_alt", Message: "Beschreibe das Titelbild mit höchstens 500 Zeichen."}}}
			}
			coverAlt = strings.TrimSpace(cover.Alt)
		}
		if len(cover.Data) > 0 {
			photo, w, h, err := prepareCover(cover.Data)
			if err != nil {
				return "", err
			}
			if s.storage == nil {
				return "", ErrStorage
			}
			newKey = "calendar/covers/" + publicid.New() + ".jpg"
			if err := s.storage.Upload(ctx, newKey, bytes.NewReader(photo), int64(len(photo)), "image/jpeg"); err != nil {
				return "", ErrStorage
			}
			coverKey, width, height = newKey, int64(w), int64(h)
		}
	}
	title, location := strings.TrimSpace(d.Title), strings.TrimSpace(d.Location)
	ref, err := withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (string, error) {
		if err := q.LockEventWriter(ctx, lockID); err != nil {
			return "", err
		}
		if err := requireEditorialRole(ctx, q, user); err != nil {
			return "", err
		}
		if event != "" {
			cur, err := q.GetEventCover(ctx, eventID)
			if err != nil {
				return "", notFound(err)
			}
			if cur.CoverKey != oldKey {
				return "", errors.New("Der Termin wurde inzwischen geändert. Lade ihn erneut.")
			}
		}
		var err error
		if event == "" {
			if eventID, err = publicid.NextInteger(ctx, tx, "events"); err != nil {
				return "", err
			}
			err = q.CreateEvent(ctx, database.CreateEventParams{
				ID: eventID, Title: title, Body: body, BodyFormat: format, EventDate: date, Location: location, UserID: user,
				CoverKey: coverKey, CoverAlt: coverAlt, CoverWidth: width, CoverHeight: height,
			})
		} else {
			err = q.UpdateEvent(ctx, database.UpdateEventParams{
				ID: eventID, Title: title, Body: body, BodyFormat: format, EventDate: date, Location: location,
				CoverKey: coverKey, CoverAlt: coverAlt, CoverWidth: width, CoverHeight: height,
			})
		}
		if err != nil {
			return "", err
		}
		if oldKey != coverKey {
			if err := q.ClearEventCover(ctx, eventID); err != nil {
				return "", err
			}
		}
		return ensureIntID(ctx, tx, "events", eventID)
	})
	if err != nil {
		return "", err
	}
	committed = true
	audit.Content(ctx, audit.EventContentEventSaved, title, urls.Event(ref))
	if _, ok := sourceToken(oldKey, "calendar/covers/", ".jpg"); ok && oldKey != coverKey && s.storage != nil {
		deleteBlobBestEffort(ctx, nil, s.storage.Delete, oldKey)
	}
	return ref, nil
}

func (s *Events) FindPage(ctx context.Context, now time.Time, page, size int, upcomingOnly bool) ([]Event, int, error) {
	now = now.In(Berlin)
	today := now.Format("2006-01-02")
	midnight := FormatUTC(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, Berlin))
	count, err := s.q.CountEvents(ctx, database.CountEventsParams{UpcomingOnly: upcomingOnly, Today: today, Midnight: midnight})
	if err != nil {
		return nil, 0, err
	}
	offset, limit := pageOffsetLimit(page, size, int(count))
	rows, err := s.q.ListEvents(ctx, database.ListEventsParams{
		UpcomingOnly: upcomingOnly, Today: today, Midnight: midnight, PageSize: limit, PageOffset: offset,
	})
	if err != nil {
		return nil, 0, err
	}
	result := make([]Event, 0, len(rows))
	for _, row := range rows {
		e := eventFromRow(row.Event, row.AlbumHasPhotos != 0)
		if err := s.references(ctx, &e); err != nil {
			return nil, 0, err
		}
		result = append(result, e)
	}
	return result, int(count), nil
}

func GroupEvents(records []Event, now time.Time) (upcoming, past []Event) {
	today := now.In(Berlin).Format("2006-01-02")
	for _, event := range records {
		date := event.SortDate()
		if stamp, err := time.Parse(time.RFC3339, date); err == nil {
			date = stamp.In(Berlin).Format(time.DateOnly)
		}
		if event.SourceStatus == "cancelled" || len(date) >= 10 && date[:10] < today {
			past = append(past, event)
		} else {
			upcoming = append(upcoming, event)
		}
	}
	slices.SortStableFunc(upcoming, func(a, b Event) int {
		da, db := a.SortDate(), b.SortDate()
		if da == "" && db != "" {
			return 1
		}
		if da != "" && db == "" {
			return -1
		}
		return cmp.Compare(da, db)
	})
	slices.SortStableFunc(past, func(a, b Event) int { return cmp.Compare(b.SortDate(), a.SortDate()) })
	return upcoming, past
}

func prepareCover(data []byte) ([]byte, int, int, error) {
	const maxSide = 1600
	invalidErr := &ValidationError{Fields: []FieldError{{Field: "cover", Message: "Wähle ein JPEG-, PNG- oder WebP-Bild mit höchstens 6 MB und 24 Megapixeln."}}}
	if len(data) == 0 || len(data) > MaxCoverBytes {
		return nil, 0, 0, invalidErr
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 12000 || cfg.Height > 12000 || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
		return nil, 0, 0, invalidErr
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, invalidErr
	}
	w, h := cfg.Width, cfg.Height
	if max(w, h) > maxSide {
		factor := float64(maxSide) / float64(max(w, h))
		w, h = max(1, int(float64(w)*factor)), max(1, int(float64(h)*factor))
	}
	target := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(target, target.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	xdraw.CatmullRom.Scale(target, target.Bounds(), source, source.Bounds(), draw.Over, nil)
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, target, &jpeg.Options{Quality: 88}); err != nil {
		return nil, 0, 0, err
	}
	return encoded.Bytes(), w, h, nil
}

func (s *Events) OpenCover(ctx context.Context, event string) (*storage.Object, error) {
	id, err := resolveIntID(ctx, s.db, "events", event)
	if err != nil {
		return nil, err
	}
	cover, err := s.q.GetEventCover(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	if _, ok := sourceToken(cover.CoverKey, "calendar/covers/", ".jpg"); !ok {
		return nil, ErrNotFound
	}
	return openImageObject(ctx, s.storage, cover.CoverKey, "image/jpeg")
}

func schedule(d EventDraft) (string, error) {
	if strings.TrimSpace(d.Date) == "" {
		return "", nil
	}
	parsed, err := time.Parse("2.1.2006", strings.TrimSpace(d.Date))
	if err != nil {
		return "", err
	}
	date := parsed.Format("2006-01-02")
	if strings.TrimSpace(d.Time) == "" {
		return date, nil
	}
	stamp, err := LocalTimestamp(date + "T" + strings.TrimSpace(d.Time))
	if err != nil {
		return "", &ValidationError{Fields: []FieldError{{Field: "time", Message: "Diese Uhrzeit ist wegen der Zeitumstellung nicht eindeutig oder existiert nicht. Wähle eine andere Uhrzeit."}}}
	}
	return stamp, nil
}

func (s *Events) references(ctx context.Context, e *Event) error {
	var err error
	if e.ID, err = publicid.Lookup(ctx, s.db, "events", e.InternalID); err != nil {
		return err
	}
	for _, link := range []struct {
		id  sql.NullInt64
		ns  string
		out *string
	}{
		{e.LegacyPostID, "posts", &e.LegacyPostPublicID},
		{e.AlbumID, "albums", &e.AlbumPublicID},
		{e.AlbumCoverID, "media", &e.AlbumCoverPublicID},
	} {
		if link.id.Valid {
			if *link.out, err = lookupID(ctx, s.db, link.ns, link.id.Int64); err != nil {
				return err
			}
		}
	}
	return nil
}
