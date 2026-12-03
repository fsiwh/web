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
	page.setFilter(filter, EditorialCategories())
	f := page.Filter
	query := strings.ToLower(f.Query)
	eventMatches := formatEventMatches(f.EventMatches)

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	q := database.New(tx)

	total, err := q.CountEditorialEntries(ctx, database.CountEditorialEntriesParams{
		CategoryFilter: string(f.Category),
		OutcomeFilter:  string(f.Outcome),
		Search:         query,
		EventMatches:   eventMatches,
	})
	if err != nil {
		return page, err
	}
	page.Total = int(total)
	rows, err := q.ListEditorialEntries(ctx, database.ListEditorialEntriesParams{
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
		page.Entries = append(page.Entries, Entry{
			OccurredAt: row.OccurredAt,
			Event:      Event(row.Event),
			Category:   Category(row.Category),
			Outcome:    Outcome(row.Outcome),
			Decision:   row.Decision,
			Content:    row.Content,
			ContentURL: row.ContentUrl,
		})
	}
	return page, tx.Commit()
}
