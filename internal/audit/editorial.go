package audit

import (
	"context"
	"database/sql"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
)

func (s *Store) EditorialList(ctx context.Context, filter Filter, number int) (Page, error) {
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
	options, err := q.ListEditorialOptions(ctx)
	if err != nil {
		return page, err
	}
	for _, option := range options {
		page.addOptions(option.Event, option.Outcome)
	}
	page.setFilter(filter)
	f := page.Filter
	query := strings.ToLower(f.Query)
	total, err := q.CountEditorialEntries(ctx, database.CountEditorialEntriesParams{EventFilter: f.Event, OutcomeFilter: f.Outcome, Search: query})
	if err != nil {
		return page, err
	}
	page.Total = int(total)
	rows, err := q.ListEditorialEntries(ctx, database.ListEditorialEntriesParams{EventFilter: f.Event, OutcomeFilter: f.Outcome, Search: query, PageSize: PerPage, PageOffset: int64(number-1) * PerPage})
	if err != nil {
		return page, err
	}
	for _, row := range rows {
		page.Entries = append(page.Entries, Entry{OccurredAt: row.OccurredAt, Event: row.Event, Outcome: row.Outcome, Content: row.Content, ContentURL: row.ContentUrl})
	}
	return page, tx.Commit()
}
