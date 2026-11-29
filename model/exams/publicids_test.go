package exams

import (
	"errors"
	"reflect"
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
	catalog, _, err := s.CatalogPage(ctx, filter, 1, 20)
	mustSucceed(t, err)
	found := catalog.Documents()
	if len(found) != 1 || found[0].ID != documentID || found[0].ModuleID != moduleID || found[0].ProgramID != programID {
		t.Fatalf("stable filter or IDs lost after rename: %+v", found)
	}
	if catalog.ProgramLabel(programID) != "Umbenannt (B. Sc.)" {
		t.Fatal("program label did not follow rename")
	}

	expectOpenError(t, s, ErrNotFound, 1, "102")
	if _, _, err := s.ModulePage(ctx, "10", Filter{}, 1, 20); !errors.Is(err, ErrNotFound) {
		t.Fatal("internal module ID accepted at service boundary")
	}
	if _, err := s.Revision(ctx, 1, "102"); !errors.Is(err, ErrNotFound) {
		t.Fatal("internal revision ID accepted at service boundary")
	}
}

func TestExamSettingsRoundTripAndExplicitClear(t *testing.T) {
	s, db := examsService(t)
	ctx := t.Context()
	execFixture(t, db, "UPDATE users SET program_id=1 WHERE id=1")
	defaults := mustValue(s.Settings(ctx, 1))(t)
	if !reflect.DeepEqual(defaults.Programs, []string{testPublicID(t, db, "programs", "1")}) || !reflect.DeepEqual(defaults.Degrees, []string{"bachelor"}) || len(defaults.Versions) != 0 {
		t.Fatalf("legacy account qualification did not supply defaults: %+v", defaults)
	}
	chosen := Filter{Programs: []string{"all"}, Degrees: []string{"bachelor", "master"}, Versions: []string{"2023"}}
	mustSucceed(t, s.SaveSettings(ctx, 1, chosen))
	restored := mustValue(NewService(db, s.storage).Settings(ctx, 1))(t)
	if !reflect.DeepEqual(restored, chosen) {
		t.Fatalf("settings lost on restart: %+v, want %+v", restored, chosen)
	}
	catalog, total, err := s.CatalogPage(ctx, restored, 1, 20)
	if err != nil || total != 2 || len(catalog.Documents()) != 2 {
		t.Fatalf("all-program SQL/in-memory mismatch: %d %v", total, err)
	}
	mustSucceed(t, s.SaveSettings(ctx, 1, Filter{}))
	if empty := mustValue(s.Settings(ctx, 1))(t); len(empty.Programs) != 0 {
		t.Fatal("explicit clear fell back to account qualification")
	}
	if err := s.SaveSettings(ctx, 1, Filter{Degrees: []string{"invented"}}); err == nil {
		t.Fatal("invalid preference accepted")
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
