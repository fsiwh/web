package meetings

import (
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/publicid"
)

func TestHistoricalIDsResolveOriginalObjectsAcrossRestarts(t *testing.T) {
	s, blobs, reopen := persistentFixture(t)
	ctx := t.Context()
	files := []string{"same.pdf", "same.PDF", "historical-ä.pdf"}
	for _, filename := range files {
		execFixture(t, s.db, `INSERT INTO historical_meeting_documents(file,year,number,date,kind,note,bytes,sha256,sources,blob_key) VALUES(?,2020,1,'2020-01-02','Einladung','legacy note',1,'hash','["archive"]',?)`, filename, "original/"+filename)
		data := "original bytes: " + filename
		mustSucceed(t, blobs.Store.Upload(ctx, "original/"+filename, strings.NewReader(data), int64(len(data)), "application/pdf"))
	}
	reads := blobs.gets
	s = reopen()
	if blobs.gets != reads {
		t.Fatal("initializing historical IDs read PDF objects")
	}
	seen := make(map[string]bool)
	ids := make(map[string]string)
	for _, filename := range files {
		id, err := publicid.Lookup(ctx, s.db, "historical_documents", filename)
		mustSucceed(t, err)
		ids[filename] = id
		if !publicid.Valid(id) || seen[id] {
			t.Fatalf("invalid or duplicate historical ID %q", id)
		}
		seen[id] = true
		object, err := s.HistoricalDocumentByID(ctx, id)
		mustSucceed(t, err)
		data, err := io.ReadAll(object)
		err = errors.Join(err, object.Close())
		if err != nil || string(data) != "original bytes: "+filename {
			t.Fatalf("original bytes changed for %q: %q, %v", filename, data, err)
		}
	}
	if blobs.gets != reads+len(files) {
		t.Fatal("resolving IDs scanned unrelated objects")
	}
	all, err := s.AllContext(ctx)
	if err != nil || len(all) != 1 || len(all[0].Documents) != len(files) {
		t.Fatalf("historical catalogue did not group legacy documents: %+v, %v", all, err)
	}
	for _, d := range all[0].Documents {
		if ids[d.File] == "" || d.PublicID != ids[d.File] || d.Stored || d.Note != "legacy note" || d.Bytes != 1 || d.SHA256 != "hash" || len(d.Sources) != 1 || d.Sources[0] != "archive" {
			t.Fatalf("historical document metadata changed: %+v", d)
		}
	}
	if blobs.gets != reads+len(files) {
		t.Fatal("historical catalogue downloaded PDF objects")
	}
	for _, id := range []string{"same", "same.pdf", "h", publicid.New()} {
		if _, err := s.HistoricalDocumentByID(ctx, id); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("unknown ID %q: %v", id, err)
		}
	}
	object, err := reopen().HistoricalDocumentByID(ctx, ids["same.pdf"])
	if err != nil {
		t.Fatalf("historical ID changed across restart: %v", err)
	}
	object.Close()
}
