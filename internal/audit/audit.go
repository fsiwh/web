package audit

import (
	"context"
	"crypto/rand"
	"log/slog"
	"strings"
	"time"
)

type loggerKey struct{}
type recorderKey struct{}
type requestKey struct{}

func Content(ctx context.Context, event Event, label, path string) {
	label = strings.ReplaceAll(strings.ReplaceAll(label, "\n", ""), "\r", "")
	Audit(ctx, event, OutcomeSuccess, 0, slog.String("content_label", label), slog.String("content_url", path))
}

func Reason(value string) slog.Attr {
	return slog.String("reason", value)
}

type requestInfo struct {
	id, method, route string
	actorUserID       int64
}

func WithRecorder(ctx context.Context, value Recorder) context.Context {
	return context.WithValue(ctx, recorderKey{}, value)
}

func logger(ctx context.Context) *slog.Logger {
	if value, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok {
		return value
	}
	return slog.Default()
}

func WithLogger(ctx context.Context, value *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, value)
}

func WithActor(ctx context.Context, userID int64) context.Context {
	info, _ := ctx.Value(requestKey{}).(requestInfo)
	info.actorUserID = userID
	ctx = context.WithValue(ctx, requestKey{}, info)
	return WithLogger(ctx, logger(ctx).With("actor_user_id", userID))
}

// Log route patterns to keep recovery tokens out of logs.
func WithRequest(ctx context.Context, method, route string) (context.Context, string) {
	id := rand.Text()
	ctx = context.WithValue(ctx, requestKey{}, requestInfo{id: id, method: method, route: route})
	return WithLogger(ctx, logger(ctx).With("request_id", id, "method", method, "route", route)), id
}

// Log records operational telemetry to structured logs only, without persisting to the audit table.
func Log(ctx context.Context, event, outcome string, userID int64, details ...slog.Attr) {
	attributes := []slog.Attr{slog.String("event", event), slog.String("outcome", outcome)}
	if userID != 0 {
		attributes = append(attributes, slog.Int64("user_id", userID))
	}
	attributes = append(attributes, details...)
	logger(ctx).LogAttrs(ctx, slog.LevelInfo, "audit", attributes...)
}

func Audit(ctx context.Context, event Event, outcome Outcome, userID int64, details ...slog.Attr) {
	category := EventCategory(event)
	attributes := []slog.Attr{
		slog.String("event", string(event)),
		slog.String("category", string(category)),
		slog.String("outcome", string(outcome)),
	}
	if userID != 0 {
		attributes = append(attributes, slog.Int64("user_id", userID))
	}
	attributes = append(attributes, details...)
	logger(ctx).LogAttrs(ctx, slog.LevelInfo, "audit", attributes...)
	if recorder, ok := ctx.Value(recorderKey{}).(Recorder); ok {
		info, _ := ctx.Value(requestKey{}).(requestInfo)
		record := Record{
			Time: time.Now().UTC(), Event: event, Category: category, Outcome: outcome,
			ActorUserID: info.actorUserID, UserID: userID,
			RequestID: info.id, Method: info.method, Route: info.route, Details: details,
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := recorder.Record(writeCtx, record); err != nil {
			logger(ctx).ErrorContext(ctx, "audit persistence failed", "event", string(event), "outcome", string(outcome), "error", err)
		}
	}
}
