package exams

import (
	"errors"
	"testing"
)

func TestPublicIDsAndProgramFiltersSurviveRenames(t *testing.T) {
	s, db := examsService(t)
	ctx := t.Context()
	programID := testPublicID(t, db, "programs", "1")
	moduleID := testPublicID(t, db, "modules", "10")
	documentID := testPublicID(t, db, "documents", "102")
	filter := Filter{Programs: []string{programID}, Degrees: []string{"bachelor"}, Versions: []string{"2023"}}
	execFixture(t, db, "UPDATE programs SET name='Umbenannt (B. Sc.)' WHERE id=1; UPDATE modules SET name='Neuer Modultitel' WHERE id=10")
	for _, paged := range []bool{false, true} {
		var catalog Catalog
		var err error
		if paged {
			catalog, _, err = s.CatalogPage(ctx, filter, 1, 20)
		} else {
			catalog, err = s.Catalog(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		found := catalog.FindExams(filter)
		if len(found) != 1 || found[0].ID != documentID || found[0].ModuleID != moduleID || found[0].ProgramID != programID {
			t.Fatalf("stable filter or IDs lost after rename (paged=%v): %+v", paged, found)
		}
		if catalog.ProgramLabel(programID) != "Umbenannt (B. Sc.)" {
			t.Fatal("program label did not follow rename")
		}
	}
	expectOpenError(t, s, ErrNotFound, 1, "102")
	if _, _, err := s.ModulePage(ctx, "10", Filter{}, 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatal("internal module ID accepted at service boundary")
	}
	if _, err := s.Revision(ctx, 1, "102"); !errors.Is(err, ErrNotFound) {
		t.Fatal("internal revision ID accepted at service boundary")
	}
}

func TestAllProgramsSettings(t *testing.T) {
	s, _ := examsService(t)
	ctx := t.Context()
	all := Filter{Programs: []string{"all"}, Degrees: []string{"bachelor"}}
	mustSucceed(t, s.SaveSettings(ctx, 1, all))
	restored, err := s.Settings(ctx, 1)
	if err != nil || len(restored.Programs) != 1 || restored.Programs[0] != "all" {
		t.Fatalf("all sentinel lost: %+v %v", restored, err)
	}
	catalog, total, err := s.CatalogPage(ctx, restored, 1, 20)
	if err != nil || total != 1 || len(catalog.FindExams(restored)) != 2 {
		t.Fatalf("all-program SQL/in-memory mismatch: %d %v", total, err)
	}
}

func TestDraftReplacementAndDeletionNeverReuseDocumentIDs(t *testing.T) {
	s, db := examsService(t)
	ctx := t.Context()
	input := submission(t, db)
	first := saveDraft(t, ctx, s, 1, input)
	input.SubmissionID = first.SubmissionID
	input.Documents = [][]byte{[]byte("%PDF-1.7\nreplacement\n%%EOF")}
	second := saveDraft(t, ctx, s, 1, input)
	if first.SubmissionID != second.SubmissionID || first.IDs[0] == second.IDs[0] {
		t.Fatal("draft identity changed or document identity reused")
	}
	expectOpenError(t, s, ErrNotFound, 1, first.IDs[0])
	expectReadable(t, s, 1, second.IDs[0])

	internalID := storedExam(t, db, second.IDs[0]).ID
	execFixture(t, db, "DELETE FROM archive WHERE id=?", internalID)
	third := saveDraft(t, ctx, s, 1, submission(t, db))
	if third.IDs[0] == second.IDs[0] || storedExam(t, db, third.IDs[0]).ID == internalID {
		t.Fatal("new document reused a permanently reserved identity")
	}
}
