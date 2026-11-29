package exams

import (
	"slices"
	"testing"
)

func TestResolveModulesUsesOnlyAvailableAssignments(t *testing.T) {
	available := []Assignment{
		{ModuleID: "10", Title: "Datenbanken", Program: "Informatik", Degree: "Bachelor", Version: "2023"},
		{ModuleID: "20", Title: "Datenbanken", Program: "Wirtschaftsinformatik", Degree: "Bachelor", Version: "2017"},
		{ModuleID: "30", Title: "Mathematik", Program: "Informatik", Degree: "Bachelor", Version: "2023"},
	}
	selected, fields := ResolveModules(available, []string{"Datenbanken", "Datenbanken"})
	if len(fields) != 0 || len(selected) != 2 || selected[0] != available[0] || selected[1] != available[1] {
		t.Fatalf("invalid expansion: %+v %v", selected, fields)
	}
	if _, fields = ResolveModules(available, []string{"Unbekannt"}); fields["module_id"] == "" {
		t.Fatal("unknown title accepted")
	}
}

func TestOnePDFMultipleAssignmentsAndSharedObjectPrivacy(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	execFixture(t, db, `INSERT INTO programs(id,name) VALUES(3,'Wirtschaftsinformatik (B. Sc.)');INSERT INTO program_versions(program_id,name) VALUES(3,'2016');INSERT INTO modules(id,program_id,name) VALUES(20,3,'Datenbanken')`)
	storage := &failingStorage{writableStorage: s.storage.(writableStorage)}
	seedPublicIDs(t, db, "programs", "3")
	seedPublicIDs(t, db, "modules", "20")
	s.storage = storage
	pdf := []byte("%PDF-1.7\nshared mathematics\n%%EOF")
	input := SubmissionDraft{Date: "2026-03-27", Documents: [][]byte{pdf}, Assignments: []Assignment{{ModuleID: testPublicID(t, db, "modules", "10"), Version: "2023"}, {ModuleID: testPublicID(t, db, "modules", "11"), Version: "2023"}, {ModuleID: testPublicID(t, db, "modules", "20"), Version: "2016"}}}
	saved := saveDraft(t, ctx, s, 1, input)
	if len(saved.IDs) != 1 || storage.calls != 1 {
		t.Fatal("identical files were stored more than once")
	}
	current, err := s.Submission(ctx, 1, saved.SubmissionID, false)
	if err != nil || len(current.Assignments) != 3 || current.Count != 1 {
		t.Fatalf("assignments or document lost: %+v %v", current, err)
	}
	other := saveDraft(t, ctx, s, 3, input)
	if storage.calls != 1 {
		t.Fatal("known content was uploaded again")
	}
	expectOpenError(t, s, ErrNotFound, 1, other.IDs[0])
	mustSucceed(t, s.Submit(ctx, 1, saved.SubmissionID))
	mustSucceed(t, s.Review(ctx, 2, saved.SubmissionID, true))
	catalog := loadCatalog(t, s)
	if len(catalog.FindExams(Filter{Degrees: []string{"master"}, Versions: []string{"2016"}})) != 0 {
		t.Fatal("independent filters invented a nonexistent Master/PO combination")
	}
	for _, scope := range []Filter{{Programs: []string{testPublicID(t, db, "programs", "3")}}, {Degrees: []string{"master"}}} {
		if !slices.ContainsFunc(catalog.FindExams(scope), func(e Exam) bool { return e.ID == saved.IDs[0] }) {
			t.Fatalf("document not discoverable through %+v", scope)
		}
	}
	module, ok := catalog.FindModule(testPublicID(t, db, "modules", "10"), Filter{})
	copies := 0
	for _, exam := range module.Exams {
		if exam.ID == saved.IDs[0] {
			copies++
		}
	}
	if !ok || copies != 1 {
		t.Fatalf("want one PDF across placements, got %d", copies)
	}
	// Replacing another owner's draft cannot remove the shared approved object.
	input.SubmissionID = other.SubmissionID
	input.Documents = [][]byte{[]byte("%PDF-1.7\nreplacement\n%%EOF")}
	saveDraft(t, ctx, s, 3, input)
	if got := downloadedExam(t, s, 3, saved.IDs[0]); got != string(pdf) {
		t.Fatal("draft replacement damaged a shared public PDF")
	}
	// Invalid PO combinations must fail before touching blob storage.
	before := storage.calls
	input.SubmissionID = ""
	input.Assignments = []Assignment{{ModuleID: testPublicID(t, db, "modules", "11"), Version: "2016"}}
	if _, err := s.SaveDraft(ctx, 1, input); err == nil || storage.calls != before {
		t.Fatal("invalid module/PO combination contacted storage")
	}
}

func TestExamSettingsPersistAndUseAccountQualification(t *testing.T) {
	s, db := examsService(t)
	ctx := t.Context()
	execFixture(t, db, "UPDATE users SET program_id=1 WHERE id=1")
	defaults, err := s.Settings(ctx, 1)
	if err != nil || len(defaults.Programs) != 1 || defaults.Programs[0] != testPublicID(t, db, "programs", "1") || defaults.Degrees[0] != "bachelor" || len(defaults.Versions) != 0 {
		t.Fatalf("account defaults: %+v %v", defaults, err)
	}
	chosen := Filter{Programs: []string{testPublicID(t, db, "programs", "1")}, Degrees: []string{"bachelor", "master"}, Versions: []string{"2023"}}
	mustSucceed(t, s.SaveSettings(ctx, 1, chosen))
	restored, err := NewService(db, s.storage).Settings(ctx, 1)
	if err != nil || len(restored.Degrees) != 2 || restored.Versions[0] != "2023" {
		t.Fatal("settings did not survive service restart")
	}
	mustSucceed(t, s.SaveSettings(ctx, 1, Filter{}))
	empty, err := s.Settings(ctx, 1)
	if err != nil || len(empty.Programs) != 0 {
		t.Fatal("explicitly cleared settings fell back to account program")
	}
	if err := s.SaveSettings(ctx, 1, Filter{Degrees: []string{"invented"}}); err == nil {
		t.Fatal("invalid preference accepted")
	}
}
