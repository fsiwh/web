package exams

import (
	"errors"
	"testing"
)

func TestSQLExamPagesKeepGroupsFiltersAndLatestRevisions(t *testing.T) {
	s, db := examsService(t)
	ctx := t.Context()
	catalog, total, err := s.CatalogPage(ctx, Filter{}, 1, 1)
	modules := catalog.ExamModules()
	if err != nil || total != 2 || len(modules) != 1 || modules[0].ID != testPublicID(t, db, "modules", "10") || len(modules[0].Exams) != 2 {
		t.Fatalf("group page: %+v %d %v", modules, total, err)
	}
	for _, tc := range []struct {
		filter          Filter
		size, documents int
		firstModule     string
	}{
		{Filter{Query: " SQL "}, 20, 2, ""},
		{Filter{Programs: []string{testPublicID(t, db, "programs", "2")}, Degrees: []string{"master"}}, 1, 1, "11"},
		{Filter{Degrees: []string{"bachelor", "master"}, Versions: []string{"2017", "2023"}}, 20, 3, ""},
		{Filter{Degrees: []string{"master"}, Versions: []string{"2017"}}, 20, 0, ""},
	} {
		page, total, err := s.CatalogPage(ctx, tc.filter, 1, tc.size)
		if n := len(page.Documents()); err != nil || n != tc.documents {
			t.Fatalf("filter %+v = %d, want %d: %v", tc.filter, n, tc.documents, err)
		}
		if modules := page.ExamModules(); tc.firstModule != "" && (total != 1 || len(modules) != 1 || modules[0].ID != testPublicID(t, db, "modules", tc.firstModule)) {
			t.Fatalf("filter did not precede pagination: %+v, total %d", modules, total)
		}
	}
	for page, want := range []string{"102", "101"} {
		module, total, err := s.ModulePage(ctx, testPublicID(t, db, "modules", "10"), Filter{}, page+1, 1)
		if err != nil || total != 2 || len(module.Exams) != 1 || module.Exams[0].ID != testPublicID(t, db, "documents", want) {
			t.Fatalf("module page: %+v %d %v", module, total, err)
		}
	}
	module, total, err := s.ModulePage(ctx, testPublicID(t, db, "modules", "12"), Filter{}, 1, 20)
	if err != nil || module.ID != testPublicID(t, db, "modules", "12") || total != 0 || len(module.Exams) != 0 {
		t.Fatalf("empty module: %+v %d %v", module, total, err)
	}
	if _, _, err := s.ModulePage(ctx, "999", Filter{}, 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing module: %v", err)
	}
	execFixture(t, db, `UPDATE programs SET deleted_at='2026-01-01T00:00:00Z' WHERE id=1`)
	if docs := loadCatalog(t, s).Documents(); len(docs) != 1 || docs[0].ModuleID != testPublicID(t, db, "modules", "11") {
		t.Fatal("deleted programme exposed documents", docs)
	}
}
