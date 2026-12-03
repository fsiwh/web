package audit_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func onlyAuditEvent(t *testing.T, queries *fixture.Queries) fixture.Audit {
	t.Helper()
	events, err := queries.ListAuditEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d audit events, want 1", len(events))
	}
	return events[0]
}

func TestAuditRecordRedaction(t *testing.T) {
	t.Run("canceled request retains history", auditCanceledRequest)
	t.Run("storage failure retains structured log", auditStorageFailure)
	t.Run("content records only selected fields", auditContentFields)
}

func auditCanceledRequest(t *testing.T) {
	db, err := database.NewConnection(testdb.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := audit.WithLogger(t.Context(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx = audit.WithRecorder(ctx, audit.NewStore(db))
	ctx, requestID := audit.WithRequest(ctx, "POST", "POST /admin/submissions/{submission}/review")
	ctx = audit.WithActor(ctx, 900)
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	audit.Audit(ctx, audit.EventExamReviewed, audit.OutcomeSuccess, 42,
		slog.String("submission_id", "public-submission"),
		slog.Group("change", slog.String("status", "approved")))
	queries := fixture.New(db)
	event := onlyAuditEvent(t, queries)
	var details struct {
		SubmissionID string `json:"submission_id"`
		Change       struct {
			Status string `json:"status"`
		} `json:"change"`
	}
	if err := json.Unmarshal([]byte(event.Details), &details); err != nil {
		t.Fatal(err)
	}
	if !event.ActorUserID.Valid || event.ActorUserID.Int64 != 900 || !event.UserID.Valid || event.UserID.Int64 != 42 || event.RequestID != requestID || event.Event != string(audit.EventExamReviewed) || event.Category != string(audit.CategoryExams) || event.Outcome != string(audit.OutcomeSuccess) || event.Method != "POST" || event.Route != "POST /admin/submissions/{submission}/review" || details.SubmissionID != "public-submission" || details.Change.Status != "approved" {
		t.Fatal("persisted audit lost correlation, actor, subject or details")
	}
	if _, err := time.Parse(time.RFC3339Nano, event.OccurredAt); err != nil || !strings.HasSuffix(event.OccurredAt, "Z") {
		t.Fatal("audit timestamp is not UTC RFC3339", err)
	}
	if _, err := database.New(db).CreateUser(t.Context(), database.CreateUserParams{
		ID: 42, Email: "person@example.org", Name: "Person", Password: "unused",
	}); err != nil {
		t.Fatal(err)
	}
	if deleted, err := queries.DeleteAuditTestUser(t.Context(), 42); err != nil || deleted != 1 {
		t.Fatalf("audit history interfered with account deletion: deleted %d users, err = %v", deleted, err)
	}
	if count, err := queries.CountAuditEventsByUser(t.Context(), sql.NullInt64{Int64: 42, Valid: true}); err != nil || count != 1 {
		t.Fatalf("audit history did not survive deletion: got %d events, err = %v", count, err)
	}
	page, err := audit.NewStore(db).List(t.Context(), audit.Filter{Category: audit.CategoryExams}, 1)
	if err != nil || page.Total != 1 || len(page.Entries) != 1 {
		t.Fatalf("deleted subject's event was not listed: %+v, %v", page, err)
	}
	if got := page.Entries[0].User; got != (audit.Account{ID: 42}) {
		t.Errorf("deleted subject projection = %+v, want only historical ID", got)
	}
}

func auditStorageFailure(t *testing.T) {
	db, err := database.NewConnection(testdb.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	var logs bytes.Buffer
	ctx := audit.WithLogger(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)))
	ctx = audit.WithRecorder(ctx, audit.NewStore(db))
	audit.Audit(ctx, audit.EventAccountLogin, audit.OutcomeSuccess, 42)
	if !strings.Contains(logs.String(), `"event":"account.login"`) || !strings.Contains(logs.String(), "audit persistence failed") {
		t.Fatal("storage failure lost the event or was not reported")
	}
}

func auditContentFields(t *testing.T) {
	db, err := database.NewConnection(testdb.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var logs bytes.Buffer
	ctx := audit.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	ctx = audit.WithRecorder(ctx, audit.NewStore(db))
	ctx, requestID := audit.WithRequest(ctx, "POST", "POST /admin/news/{news}")
	ctx = audit.WithActor(ctx, 42)
	audit.Content(ctx, audit.EventContentNewsSaved, "Council\r\nNews", "/news")
	event := onlyAuditEvent(t, fixture.New(db))
	var details map[string]string
	if err := json.Unmarshal([]byte(event.Details), &details); err != nil {
		t.Fatal(err)
	}
	if len(details) != 2 || details["content_label"] != "CouncilNews" || details["content_url"] != "/news" || !event.ActorUserID.Valid || event.ActorUserID.Int64 != 42 || event.UserID.Valid {
		t.Errorf("content event contains unexpected metadata: details=%v actor=%+v subject=%+v", details, event.ActorUserID, event.UserID)
	}
	if strings.Count(logs.String(), "\n") != 1 || strings.Contains(logs.String(), "\r") || !strings.Contains(logs.String(), "request_id="+requestID) || !strings.Contains(logs.String(), "content_label=CouncilNews") || strings.Contains(logs.String(), " user_id=") {
		t.Errorf("unexpected content log: %q", logs.String())
	}
}

func TestEditorialAuditProjection(t *testing.T) {
	db, err := database.NewConnection(testdb.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := database.New(db).CreateUser(t.Context(), database.CreateUserParams{
		ID: 42, Email: "alex@example.org", Name: "Alex Example", Password: "unused",
	}); err != nil {
		t.Fatal(err)
	}
	queries := fixture.New(db)
	for _, submission := range []struct {
		id, status, publicID string
		retired              int64
	}{
		{"current", "pending", "Request000A", 0},
		{"private", "draft", "Request000E", 0},
		{"retired", "pending", "Request000I", 1},
	} {
		if err := queries.InsertAuditSubmission(t.Context(), fixture.InsertAuditSubmissionParams{
			ID: submission.id, UserID: 42, Status: submission.status,
		}); err != nil {
			t.Fatal(err)
		}
		if err := queries.InsertAuditSubmissionPublicID(t.Context(), fixture.InsertAuditSubmissionPublicIDParams{
			RecordID: submission.id, PublicID: submission.publicID, Retired: submission.retired,
		}); err != nil {
			t.Fatal(err)
		}
	}
	store := audit.NewStore(db)
	ctx := audit.WithRecorder(audit.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))), store)
	ctx = audit.WithActor(ctx, 42)
	audit.Content(ctx, audit.EventContentNewsSaved, "Council update", "/news")
	audit.Audit(ctx, audit.EventExamSubmitted, audit.OutcomeSuccess, 42, slog.String("submission_id", "Request000A"), slog.String("note", "Internal Note"))
	audit.Audit(ctx, audit.EventExamSubmissionEdited, audit.OutcomeSuccess, 42, slog.String("submission_id", "Request000E"))
	audit.Audit(ctx, audit.EventExamReviewed, audit.OutcomeSuccess, 42, slog.String("submission_id", "Request000I"))
	audit.Audit(ctx, audit.EventExamReviewed, audit.OutcomeSuccess, 42, slog.String("submission_id", "Request000M"))
	audit.Audit(ctx, audit.EventAccountLogin, audit.OutcomeFailure, 42, audit.Reason("incorrect_password"))

	for _, tc := range []struct {
		name, query string
		want        []audit.Event
	}{
		{"visible events", "", []audit.Event{audit.EventExamSubmitted, audit.EventContentNewsSaved}},
		{"visible label", " Council UPDATE ", []audit.Event{audit.EventContentNewsSaved}},
		{"account details", "Alex Example", nil},
		{"arbitrary details", "Internal Note", nil},
		{"hidden event", "exam.submission_edited", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := store.EditorialList(ctx, audit.Filter{Query: tc.query}, 1)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(page.Categories, audit.EditorialCategories()) || !slices.Equal(page.Outcomes, audit.AllOutcomes()) {
				t.Errorf("unexpected filter options: %v / %v", page.Categories, page.Outcomes)
			}
			var events []audit.Event
			for _, entry := range page.Entries {
				events = append(events, entry.Event)
				if entry.Actor != (audit.Account{}) || entry.User != (audit.Account{}) {
					t.Errorf("editorial entry exposes an account: %+v", entry)
				}
				switch entry.Event {
				case audit.EventContentNewsSaved:
					if entry.Content != "Council update" || entry.ContentURL != "/news" {
						t.Errorf("wrong news projection: %+v", entry)
					}
				case audit.EventExamSubmitted:
					if entry.Content != "Einreichung" || entry.ContentURL != "/admin/submissions/Request000A" {
						t.Errorf("wrong submission projection: %+v", entry)
					}
				}
			}
			if page.Total != len(tc.want) || !slices.Equal(events, tc.want) {
				t.Errorf("got %d events %v, want %v", page.Total, events, tc.want)
			}
		})
	}
}
