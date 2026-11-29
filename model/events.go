package model

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"sort"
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

type EventDraft struct{ Title, Body, Date, Time, Location string }

func (d EventDraft) Validate() []FieldError {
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

func (s *Events) readEvent(ctx context.Context, row database.GetCalendarEventRow, err error) (Event, error) {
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

func (s *Events) Lookup(ctx context.Context, event string) (Event, error) {
	internal, err := resolveIntID(ctx, s.db, "events", event)
	if err != nil {
		return Event{}, err
	}
	row, err := s.q.GetCalendarEvent(ctx, internal)
	return s.readEvent(ctx, row, err)
}

func (s *Events) ForPost(ctx context.Context, post string) (Event, error) {
	internal, err := resolveIntID(ctx, s.db, "posts", post)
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

func (s *Events) Save(ctx context.Context, user int64, event string, d EventDraft, rich string, cover *CoverUpload) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	if err := requireEditorialRole(ctx, q, user); err != nil {
		return "", err
	}
	var eventID int64
	var lockID *int64
	var current database.GetCalendarEventCoverRow
	if event != "" {
		eventID, err = resolveIntID(ctx, tx, "events", event)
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
				return "", ErrStorage
			}
			newKey = "calendar/covers/" + publicid.New() + ".jpg"
			if err := s.storage.Upload(ctx, newKey, bytes.NewReader(photo), int64(len(photo)), "image/jpeg"); err != nil {
				return "", ErrStorage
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
	if err := requireEditorialRole(ctx, q, user); err != nil {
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

func (s *Events) FindPage(ctx context.Context, now time.Time, page, size int, upcomingOnly bool) ([]Event, int, error) {
	now = now.In(Berlin)
	today := now.Format("2006-01-02")
	midnight := FormatUTC(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, Berlin))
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

func GroupEvents(records []Event, now time.Time) (upcoming, past []Event) {
	now = now.In(Berlin)
	for _, event := range records {
		date := event.SortDate()
		if stamp, err := time.Parse(time.RFC3339, date); err == nil {
			date = stamp.In(Berlin).Format(time.DateOnly)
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

const MaxCoverBytes = 6 << 20

type CoverUpload struct {
	Data   []byte
	Alt    string
	Remove bool
}

func (s *Events) CanPublish(ctx context.Context, user int64) error {
	return requireEditorialRole(ctx, s.q, user)
}

func prepareCover(data []byte) ([]byte, int, int, error) {
	const maxSide = 1600
	invalid := func() ([]byte, int, int, error) {
		return nil, 0, 0, &ValidationError{Fields: []FieldError{{Field: "cover", Message: "Wähle ein JPEG-, PNG- oder WebP-Bild mit höchstens 6 MB und 24 Megapixeln."}}}
	}
	if len(data) == 0 || len(data) > MaxCoverBytes {
		return invalid()
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") || config.Width <= 0 || config.Height <= 0 || config.Width > 12000 || config.Height > 12000 || int64(config.Width)*int64(config.Height) > 24000000 {
		return invalid()
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return invalid()
	}
	w, h := config.Width, config.Height
	if max(w, h) > maxSide {
		factor := float64(maxSide) / float64(max(w, h))
		w = max(1, int(float64(w)*factor))
		h = max(1, int(float64(h)*factor))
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
	cover, err := s.q.GetCalendarEventCover(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !validCoverKey(cover.CoverKey) {
		return nil, ErrNotFound
	}
	if s.storage == nil {
		return nil, ErrStorage
	}
	object, err := s.storage.GetObject(ctx, cover.CoverKey)
	if err != nil {
		return nil, ErrStorage
	}
	object.Info.ContentType = "image/jpeg"
	return object, nil
}

func validCoverKey(key string) bool {
	value := strings.TrimSuffix(strings.TrimPrefix(key, "calendar/covers/"), ".jpg")
	if (publicid.Valid(value) || storage.ValidObjectToken(value)) && key == "calendar/covers/"+value+".jpg" {
		return true
	}
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && key == "calendar/covers/"+strconv.FormatInt(id, 10)+".jpg"
}
func parseEventDate(value string) (string, error) {
	d, err := time.Parse("2.1.2006", strings.TrimSpace(value))
	return d.Format("2006-01-02"), err
}

func schedule(d EventDraft) (string, error) {
	if strings.TrimSpace(d.Date) == "" {
		return "", nil
	}
	date, err := parseEventDate(d.Date)
	if err != nil {
		return "", err
	}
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
	e.ID, err = publicid.Lookup(ctx, s.db, "events", e.InternalID)
	if err != nil {
		return err
	}
	for _, link := range []struct {
		id        sql.NullInt64
		namespace string
		out       *string
	}{
		{e.LegacyPostID, "posts", &e.LegacyPostPublicID},
		{e.AlbumID, "albums", &e.AlbumPublicID},
		{e.AlbumCoverID, "media", &e.AlbumCoverPublicID},
	} {
		if link.id.Valid {
			*link.out, err = publicid.Lookup(ctx, s.db, link.namespace, strconv.FormatInt(link.id.Int64, 10))
			if err != nil {
				return err
			}
		}
	}
	return nil
}
