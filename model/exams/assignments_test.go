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
	execFixture(t, db, `UPDATE modules SET name='Datenbanken' WHERE id=11; INSERT INTO programs(id,name) VALUES(3,'Wirtschaftsinformatik (B. Sc.)');INSERT INTO program_versions(program_id,name) VALUES(3,'2016');INSERT INTO modules(id,program_id,name) VALUES(20,3,'Datenbanken')`)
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
	for _, tc := range []struct {
		filter Filter
		want   bool
	}{
		{Filter{Degrees: []string{"master"}, Versions: []string{"2016"}}, false},
		{Filter{Programs: []string{testPublicID(t, db, "programs", "3")}}, true},
		{Filter{Degrees: []string{"master"}}, true},
	} {
		page, _, err := s.CatalogPage(ctx, tc.filter, 1, 20)
		mustSucceed(t, err)
		if got := slices.ContainsFunc(page.Documents(), func(e Exam) bool { return e.ID == saved.IDs[0] }); got != tc.want {
			t.Fatalf("document discoverable = %v for %+v", got, tc.filter)
		}
	}
	master := testPublicID(t, db, "modules", "11")
	module, _, err := s.ModulePage(ctx, master, Filter{}, 1, 1)
	if err != nil || module.ID != master || len(module.Exams) != 1 || module.Exams[0].ID != saved.IDs[0] || len(module.Exams[0].Assignments) != 3 {
		t.Fatalf("module page split merged placements or changed requested identity: %+v, %v", module, err)
	}
	page, total, err := s.CatalogPage(ctx, Filter{Degrees: []string{"bachelor"}, Versions: []string{"2016"}}, 1, 1)
	if docs := page.Documents(); err != nil || total != 1 || len(docs) != 1 || docs[0].ID != saved.IDs[0] || len(docs[0].Assignments) != 1 || docs[0].Assignments[0].ModuleID != testPublicID(t, db, "modules", "20") {
		t.Fatalf("page retained a non-matching placement: %+v, %d, %v", docs, total, err)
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
