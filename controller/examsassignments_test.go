package controller

import (
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testobjects"
)

func TestExamsAssignmentChoicesAndSettingsDefaults(t *testing.T) {
	storage := testobjects.New()
	b, db := identityBrowserWithStorage(t, storage)
	fixtureExec(t, db, `INSERT INTO programs(id,name) VALUES(1,'Informatik (B. Sc.)'),(2,'Wirtschaftsinformatik (B. Sc.)'),(3,'Informatik (M. Sc.)');
    INSERT INTO program_versions(program_id,name) VALUES(1,2016),(1,2023),(2,2023),(3,2016);
    INSERT INTO modules(id,program_id,name) VALUES(10,1,'Mathematik'),(20,2,'Mathematik'),(30,3,'Mathematik');
    INSERT INTO users(id,email,name,password,active,verified,program_id) VALUES(1,'preferences@council.example.invalid','Person','unused',1,1,1);
    INSERT INTO archive(id,group_id,user_id,module_id,version,exam_date,access_key,mime_type,nbytes,checksum) VALUES
    (100,100,1,10,2016,'2026-01-01','a','application/pdf',5,'one'),(200,200,1,20,2023,'2026-02-01','b','application/pdf',5,'two');`)
	seedPublicRefs(t, db)
	fixtureExec(t, db, `INSERT INTO study_programs(id,name) VALUES(1,'Informatik'),(2,'Wirtschaftsinformatik');
		INSERT INTO program_qualifications(legacy_program_id,study_program_id,degree) VALUES(1,1,'Bachelor'),(2,2,'Bachelor'),(3,1,'Master');
		UPDATE programs SET name=CASE WHEN id=2 THEN 'Wirtschaftsinformatik' ELSE 'Informatik' END`)
	program1 := publicRef(t, db, "study_programs", "1")
	program2 := publicRef(t, db, "study_programs", "2")
	document1 := "/exams/documents/" + publicRef(t, db, "documents", "100")
	document2 := "/exams/documents/" + publicRef(t, db, "documents", "200")
	b.expectGet("/exams/settings", 303)
	b.signInAs(1)
	b.expectGet("/exams", 200, hasText(`href="`+document1+`"`), lacksText(`href="`+document2+`"`))
	if status, body, _ := b.get("/exams?program=all"); status != 200 || !htmlContains(body, "Alle 2 Dokumente ansehen") || !strings.Contains(body, `href="`+document2+`"`) {
		t.Fatal("explicitly cleared filters still apply preferences")
	}
	b.expectGet("/exams?search=&program=&degree=&version=", 303, headerIs("Location", "/exams?program=all"))
	b.expectGet("/exams/modules/"+publicRef(t, db, "modules", "20")+"?program=all", 200, hasText(`href="`+document2+`"`))
	b.expectPost("/exams/settings", url.Values{}, 403)
	b.expectPost("/exams/settings", url.Values{"csrf": {b.csrf}, "program": {program2}, "degree": {"bachelor"}, "version": {"2023"}}, 303)
	b.expectGet("/exams", 200, hasText(`href="`+document2+`"`), lacksText(`href="`+document1+`"`))
	b.expectGet("/exams?program="+program1+"&degree=bachelor&version=2016", 200, hasText(`href="`+document1+`"`))
	for _, path := range []string{"/exams?program=all", "/exams/settings", "/exams/submissions/create"} {
		status, body, _ := b.get(path)
		controls := strings.Join(strings.Fields(body), " ")
		if status != 200 || strings.Count(controls, `name="program" type="checkbox"`) != 2 || !strings.Contains(body, `value="`+program1+`"`) || !strings.Contains(body, `value="`+program2+`"`) {
			t.Fatalf("%s must show two canonical programme choices: %d", path, status)
		}
	}
	scope := url.Values{"program": {program1, program2}, "degree": {"bachelor", "master"}, "version": {"2016", "2023"}}
	if status, body, _ := b.get("/exams/submissions/create?" + scope.Encode()); status != 200 || !htmlContains(body, `name="module" type="checkbox" value="Mathematik"`) || strings.Contains(body, `name="assignment"`) {
		t.Fatal("upload does not offer a single module choice")
	}
	scope.Set("module_selection", "1")
	scope.Set("csrf", b.csrf)
	b.expectPost("/exams/submissions/create", scope, 422, hasText("Wähle mindestens ein passendes Modul aus."))
	scope.Set("module", "Unknown module")
	b.expectPost("/exams/submissions/create", scope, 422, hasText("Wähle gültige Module aus."))
	scope.Set("module", "Mathematik")
	scope.Set("date-day", "27")
	scope.Set("date-month", "3")
	scope.Set("date-year", "2026")
	body, kind := uploadBody(t, scope, uploadFile{"files", "one.pdf", []byte("%PDF-1.7\none shared PDF\n%%EOF")})
	status, _, headers := b.request("POST", "/exams/submissions/create", kind, body)
	if status != 303 {
		t.Fatal("multiple assignments could not be submitted")
	}
	review := headers.Get("Location")
	requestID := strings.TrimSuffix(strings.TrimPrefix(review, "/exams/submissions/"), "/check")
	rows, err := db.Query(`SELECT p.module_id,p.version FROM archive a JOIN archive_placements p ON p.archive_id=a.id WHERE a.request_id=? ORDER BY p.module_id,p.version`, examInternalID(t, db, "submissions", requestID))
	must(t, err)
	var placements []string
	for rows.Next() {
		var module, version string
		must(t, rows.Scan(&module, &version))
		placements = append(placements, module+"|"+version)
	}
	must(t, rows.Err())
	rows.Close()
	if strings.Join(placements, ",") != "10|2016,10|2023,20|2023,30|2016" {
		t.Fatalf("module scope produced invalid assignments: %v", placements)
	}
	b.expectGet(review, 200, hasText("Wirtschaftsinformatik"), hasText("Master"), hasText("Prüfungsordnungen"), lacksText("Reko 2"))
	edit := strings.TrimSuffix(review, "/check") + "/edit"
	if status, body, _ := b.get(edit); status != 200 || !htmlContains(body, `name="module" type="checkbox" value="Mathematik" checked`) || strings.Contains(body, `name="assignment"`) {
		t.Fatal("editing lost module selection or reintroduced tuple choices")
	}
}
