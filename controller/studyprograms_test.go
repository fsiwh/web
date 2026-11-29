package controller

import (
	"fmt"
	"html"
	"strings"
	"testing"
)

func TestAdminStudyProgramsGroupsQualificationsAndPaginates(t *testing.T) {
	handler, db := testApplication(t)
	b := serveBrowser(t, handler)
	b.login()
	b.expectGet("/admin/programs", 200, hasText("Es sind noch keine Studiengänge vorhanden."))
	fixtureExec(t, db, `INSERT INTO study_programs(id,name) VALUES(100,'Informatik');
		INSERT INTO programs(id,name,deleted_at) VALUES(100,'Informatik B',NULL),(101,'Informatik M',NULL),(102,'Informatik alt','2026-01-01T00:00:00Z');
		INSERT INTO program_qualifications(legacy_program_id,study_program_id,degree) VALUES(100,100,'Bachelor'),(101,100,'Master'),(102,100,'');
		INSERT INTO modules(id,program_id,name,deleted_at) VALUES(100,100,'Datenbanken',NULL),(101,101,'Datenbanken',NULL),(102,101,'Entfernt','2026-01-01T00:00:00Z'),(103,102,'Veraltet',NULL)`)
	for i := 1; i <= 25; i++ {
		fixtureExec(t, db, "INSERT INTO study_programs(id,name) VALUES(?,?)", i, fmt.Sprintf("Studiengang %02d", i))
	}
	status, body, _ := b.get("/admin/programs?search=%20INFORMATIK%20&degree=master")
	if status != 200 || !strings.Contains(body, "1 Studiengang gefunden") || !strings.Contains(body, "Bachelor, Master") || !strings.Contains(body, ">2</span>") {
		t.Fatal("qualifications were not grouped, search failed or deleted associations were counted")
	}
	b.expectGet("/admin/programs?search=Studiengang", 200, hasText("25 Studiengänge gefunden"), hasText("Studiengang 01"), lacksText("Studiengang 21"), hasText(">0</span>"), hasText(html.EscapeString("/admin/programs?page=2&search=Studiengang")))
	b.expectGet("/admin/programs?page=2&search=Studiengang", 200, hasText("Studiengang 21"), lacksText("Studiengang 01"))
	b.expectGet("/admin/programs?page=3", 404)
	b.expectGet("/admin/programs?search=unbekannt", 200, hasText("Für diese Suche wurden keine Studiengänge gefunden."))
}
