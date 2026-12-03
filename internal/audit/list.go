package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
)

const PerPage = 20

type Account struct {
	ID             int64
	Name, PublicID string
}

type Entry struct {
	OccurredAt string
	Event      Event
	Category   Category
	Outcome    Outcome
	Reason     string
	Decision   string
	Field      string
	Entity     string
	Actor      Account
	User       Account
	Content    string
	ContentURL string
}

type Page struct {
	Entries    []Entry
	Total      int
	Filter     Filter
	Categories []Category
	Outcomes   []Outcome
}

type Filter struct {
	Query        string
	Category     Category
	Outcome      Outcome
	EventMatches []Event
}

func (p *Page) setFilter(filter Filter, categories []Category) {
	p.Categories = categories
	p.Outcomes = AllOutcomes()
	filter.Query = strings.TrimSpace(filter.Query)
	if !slices.Contains(p.Categories, filter.Category) {
		filter.Category = ""
	}
	if !ValidOutcome(filter.Outcome) {
		filter.Outcome = ""
	}
	p.Filter = filter
}

func formatEventMatches(events []Event) string {
	if len(events) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteByte(',')
	for _, e := range events {
		b.WriteString(string(e))
		b.WriteByte(',')
	}
	return b.String()
}

type entryDetails struct {
	Reason       string `json:"reason"`
	Decision     string `json:"decision"`
	Field        string `json:"field"`
	Entity       string `json:"entity"`
	ContentLabel string `json:"content_label"`
	ContentURL   string `json:"content_url"`
}

func parseEntryDetails(raw string) entryDetails {
	var d entryDetails
	if raw != "" && raw != "{}" {
		_ = json.Unmarshal([]byte(raw), &d)
	}
	return d
}

func (s *Store) List(ctx context.Context, filter Filter, number int) (Page, error) {
	var page Page
	if number < 1 {
		return page, sql.ErrNoRows
	}
	page.setFilter(filter, AllCategories())
	f := page.Filter
	query := strings.ToLower(f.Query)
	eventMatches := formatEventMatches(f.EventMatches)

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	q := database.New(tx)

	total, err := q.CountAuditEntries(ctx, database.CountAuditEntriesParams{
		CategoryFilter: string(f.Category),
		OutcomeFilter:  string(f.Outcome),
		Search:         query,
		EventMatches:   eventMatches,
	})
	if err != nil {
		return page, err
	}
	page.Total = int(total)
	if number > max(1, (page.Total+PerPage-1)/PerPage) {
		return page, nil
	}
	rows, err := q.ListAuditEntries(ctx, database.ListAuditEntriesParams{
		CategoryFilter: string(f.Category),
		OutcomeFilter:  string(f.Outcome),
		Search:         query,
		EventMatches:   eventMatches,
		PageSize:       PerPage,
		PageOffset:     int64(number-1) * PerPage,
	})
	if err != nil {
		return page, err
	}
	for _, row := range rows {
		d := parseEntryDetails(row.Details)
		page.Entries = append(page.Entries, Entry{
			OccurredAt: row.OccurredAt,
			Event:      Event(row.Event),
			Category:   Category(row.Category),
			Outcome:    Outcome(row.Outcome),
			Reason:     d.Reason,
			Decision:   d.Decision,
			Field:      d.Field,
			Entity:     d.Entity,
			Content:    d.ContentLabel,
			ContentURL: d.ContentURL,
			Actor:      Account{row.ActorID, row.ActorName, row.ActorPublicID},
			User:       Account{row.UserID, row.UserName, row.UserPublicID},
		})
	}
	return page, tx.Commit()
}
