package audit

import (
	"context"
	"database/sql"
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
	OccurredAt, Event, Outcome string
	Actor, User                Account
	Content, ContentURL        string
}

type Page struct {
	Entries          []Entry
	Total            int
	Filter           Filter
	Events, Outcomes []string
}

type Filter struct {
	Query, Event, Outcome string
}

func (p *Page) addOptions(event, outcome string) {
	if !slices.Contains(p.Events, event) {
		p.Events = append(p.Events, event)
	}
	if !slices.Contains(p.Outcomes, outcome) {
		p.Outcomes = append(p.Outcomes, outcome)
	}
}

func (p *Page) setFilter(filter Filter) {
	slices.Sort(p.Outcomes)
	filter.Query = strings.TrimSpace(filter.Query)
	if !slices.Contains(p.Events, filter.Event) {
		filter.Event = ""
	}
	if !slices.Contains(p.Outcomes, filter.Outcome) {
		filter.Outcome = ""
	}
	p.Filter = filter
}

func (s *Store) List(ctx context.Context, filter Filter, number int) (Page, error) {
	var page Page
	if number < 1 {
		return page, sql.ErrNoRows
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	q := database.New(tx)
	options, err := q.ListAuditOptions(ctx)
	if err != nil {
		return page, err
	}
	for _, option := range options {
		page.addOptions(option.Event, option.Outcome)
	}
	page.setFilter(filter)
	f := page.Filter
	query := strings.ToLower(f.Query)
	total, err := q.CountAuditEntries(ctx, database.CountAuditEntriesParams{EventFilter: f.Event, OutcomeFilter: f.Outcome, Search: query})
	if err != nil {
		return page, err
	}
	page.Total = int(total)
	if number > max(1, (page.Total+PerPage-1)/PerPage) {
		return page, nil
	}
	rows, err := q.ListAuditEntries(ctx, database.ListAuditEntriesParams{EventFilter: f.Event, OutcomeFilter: f.Outcome, Search: query, PageSize: PerPage, PageOffset: int64(number-1) * PerPage})
	if err != nil {
		return page, err
	}
	for _, row := range rows {
		page.Entries = append(page.Entries, Entry{OccurredAt: row.OccurredAt, Event: row.Event, Outcome: row.Outcome,
			Actor: Account{row.ActorID, row.ActorName, row.ActorPublicID}, User: Account{row.UserID, row.UserName, row.UserPublicID}})
	}
	return page, tx.Commit()
}
