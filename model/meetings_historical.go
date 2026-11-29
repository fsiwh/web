package model

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

func historicalFiles(ctx context.Context, db *sql.DB, queries *database.Queries) (map[string]string, error) {
	filenames, err := queries.ListHistoricalMeetingFilenames(ctx)
	if err != nil {
		return nil, err
	}
	files := make(map[string]string, len(filenames))
	for _, filename := range filenames {
		id, err := publicid.Ensure(ctx, db, "historical_documents", filename)
		if err != nil {
			return nil, err
		}
		files[id] = filename
	}
	return files, nil
}

func (s *Meetings) HistoricalDocumentByID(ctx context.Context, id string) (*storage.Object, error) {
	filename, exists := s.historicalFiles[id]
	if !exists {
		return nil, sql.ErrNoRows
	}
	key, err := s.queries.GetHistoricalMeetingBlobKey(ctx, filename)
	if err != nil {
		return nil, err
	}
	return s.blobs.GetObject(ctx, key)
}

func (s *Meetings) historical(ctx context.Context, queries *database.Queries) ([]Meeting, error) {
	rows, err := queries.ListHistoricalMeetingDocuments(ctx)
	if err != nil {
		return nil, err
	}
	var records []Meeting
	for _, row := range rows {
		m := Meeting{Year: int(row.Year), Number: int(row.Number), Date: row.Date}
		d := Document{Kind: row.Kind, File: row.File, Note: row.Note, Bytes: int(row.Bytes), SHA256: row.Sha256}
		if err := json.Unmarshal([]byte(row.Sources), &d.Sources); err != nil {
			return nil, err
		}
		for id, filename := range s.historicalFiles {
			if filename == d.File {
				d.PublicID = id
				break
			}
		}
		if len(records) == 0 || records[len(records)-1].Date != m.Date || records[len(records)-1].Number != m.Number {
			records = append(records, m)
		}
		records[len(records)-1].Documents = append(records[len(records)-1].Documents, d)
	}
	return records, nil
}
