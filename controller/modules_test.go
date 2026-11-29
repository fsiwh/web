package controller

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"testing"
)

func TestAdminModuleListFiltersAndPagination(t *testing.T) {
	handler, db := testApplication(t)
	b := serveBrowser(t, handler)
	b.login()
	b.expectGet("/admin/modules", 200, hasText("Es sind noch keine Module vorhanden."))
	fixtureExec(t, db, `INSERT INTO programs(id,name) VALUES(1,'Informatik (B. Sc.)'),(2,'Informatik (M. Sc.)'),(3,'Alt');
		INSERT INTO study_programs(id,name) VALUES(1,'Informatik');
		INSERT INTO program_qualifications(legacy_program_id,study_program_id,degree) VALUES(1,1,'Bachelor'),(2,1,'Master');
		UPDATE programs SET deleted_at='2026-01-01T00:00:00Z' WHERE id=3;
		INSERT INTO modules(id,program_id,name,deleted_at) VALUES(100,2,'Datenbanken 01',NULL),(101,1,'Gelöschtes Modul','2026-01-01T00:00:00Z'),(102,3,'Alter Studiengang',NULL)`)
	for i := 1; i <= 25; i++ {
		fixtureExec(t, db, "INSERT INTO modules(id,program_id,name) VALUES(?,1,?)", i, fmt.Sprintf("Datenbanken %02d", i))
	}
	seedPublicRefs(t, db)
	program := publicRef(t, db, "study_programs", "1")
	query := url.Values{"search": {"  DATENBANKEN  "}, "program": {program}, "degree": {"bachelor"}}
	status, body, _ := b.get("/admin/modules?" + query.Encode())
	if status != 200 || !strings.Contains(body, "25 Module gefunden") || !strings.Contains(body, "Datenbanken 01") || strings.Contains(body, "Datenbanken 21") || strings.Contains(body, ">Master</span>") {
		t.Fatal("module search did not combine program and degree, or page size is wrong")
	}
	if strings.Count(body, ">Informatik</option>") != 1 {
		t.Fatal("canonical study-program filter duplicated")
	}
	link := "/admin/modules?degree=bachelor&page=2&program=" + program + "&search=DATENBANKEN"
	if !strings.Contains(body, html.EscapeString(link)) {
		t.Fatal("pagination lost filters")
	}
	b.expectGet(link, 200, hasText("Datenbanken 21"), lacksText("Datenbanken 01"))
	b.expectGet(strings.Replace(link, "page=2", "page=3", 1), 404)
	b.expectGet("/admin/modules", 200, hasText("26 Module gefunden"), lacksText("Gelöschtes Modul"), lacksText("Alter Studiengang"))
	b.expectGet("/admin/modules?search=unbekannt", 200, hasText("Für diese Suche wurden keine Module gefunden."))
}
