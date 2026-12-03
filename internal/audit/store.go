package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
)

type Record struct {
	Time                     time.Time
	Event                    Event
	Category                 Category
	Outcome                  Outcome
	ActorUserID, UserID      int64
	RequestID, Method, Route string
	Details                  []slog.Attr
}

type Recorder interface {
	Record(context.Context, Record) error
}

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) Record(ctx context.Context, record Record) error {
	details, err := json.Marshal(attributes(record.Details))
	if err != nil {
		return err
	}
	var actor, user *int64
	if record.ActorUserID != 0 {
		actor = &record.ActorUserID
	}
	if record.UserID != 0 {
		user = &record.UserID
	}
	category := record.Category
	if category == "" {
		category = EventCategory(record.Event)
	}
	return database.New(s.db).InsertAudit(ctx, database.InsertAuditParams{
		OccurredAt: record.Time.UTC().Format(time.RFC3339), Event: string(record.Event), Category: string(category), Outcome: string(record.Outcome),
		ActorUserID: actor, UserID: user, RequestID: record.RequestID, Method: record.Method, Route: record.Route, Details: string(details),
	})
}

func attributes(values []slog.Attr) map[string]any {
	result := map[string]any{}
	for _, attribute := range values {
		value := attribute.Value.Resolve()
		if value.Kind() == slog.KindGroup {
			result[attribute.Key] = attributes(value.Group())
		} else {
			result[attribute.Key] = value.Any()
		}
	}
	return result
}
