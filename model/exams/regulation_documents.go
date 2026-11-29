package exams

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/model/meetings"
	"github.com/fachschaftinformatik/web/storage"
)

func (s *Service) ImportRegulationDocuments(ctx context.Context, directory string) error {
	provider, ok := s.storage.(writableStorage)
	if !ok {
		return ErrStorage
	}
	queries := database.New(s.db)
	documents := map[string]bool{}
	for _, source := range regulationSources() {
		all := append([]RegulationDocument{source.PO, source.Handbook}, source.Amendments...)
		all = append(all, source.Additional...)
		for _, d := range all {
			documents[d.URL] = true
		}
	}
	for source := range documents {
		u, err := url.Parse(source)
		if err != nil {
			return err
		}
		filename := filepath.Base(u.Path)
		data, err := os.ReadFile(filepath.Join(directory, filename))
		if err != nil {
			return err
		}
		if len(data) > meetings.MaxPDFBytes || !bytes.HasPrefix(data, []byte("%PDF-")) {
			return fmt.Errorf("invalid PDF: %s", filename)
		}
		digest := sha256.Sum256(data)
		checksum := hex.EncodeToString(digest[:])
		snapshot, err := queries.ExamRegulationSnapshot(ctx, source)
		if err == nil {
			if snapshot.Sha256 != checksum {
				return fmt.Errorf("snapshot differs: %s", filename)
			}
			if err := verifyStoredObject(ctx, s.storage, snapshot.BlobKey, checksum, snapshot.Nbytes); err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id := publicid.New()
		key := "regulations/" + storage.NewObjectToken() + "/" + filename
		if err = provider.Upload(ctx, key, bytes.NewReader(data), int64(len(data)), "application/pdf"); err != nil {
			_ = provider.Delete(ctx, key)
			return err
		}
		err = queries.ExamInsertRegulationDocument(ctx, database.ExamInsertRegulationDocumentParams{
			ID: id, SourceUrl: source, Filename: filename, BlobKey: key, Sha256: checksum, Nbytes: int64(len(data)),
		})
		if err != nil {
			return errors.Join(err, provider.Delete(ctx, key))
		}
	}
	return nil
}

func (s *Service) RegulationDocument(ctx context.Context, id string) (*storage.Object, string, error) {
	document, err := database.New(s.db).ExamRegulationDocument(ctx, id)
	if err != nil {
		return nil, "", err
	}
	object, err := s.storage.GetObject(ctx, document.BlobKey)
	return object, document.Filename, err
}

func (s *Service) storedRegulationSources(ctx context.Context) ([]RegulationSource, error) {
	rows, err := database.New(s.db).ExamRegulationLinks(ctx)
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, row := range rows {
		links[row.SourceUrl] = "/admin/regulation-documents/" + row.ID
	}
	sources := regulationSources()
	replace := func(d *RegulationDocument) {
		if link := links[d.URL]; link != "" {
			d.URL = link
		}
	}
	for i := range sources {
		source := &sources[i]
		replace(&source.PO)
		replace(&source.Handbook)
		for j := range source.Amendments {
			replace(&source.Amendments[j])
		}
		for j := range source.Additional {
			replace(&source.Additional[j])
		}
	}
	return sources, nil
}
