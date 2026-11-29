package controller

import (
	"fmt"
	"html"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/urls"
)

func TestAdminRegulationListAndSourceDetails(t *testing.T) {
	handler, db := testApplication(t)
	b := serveBrowser(t, handler)
	b.login()
	fixtureExec(t, db, `INSERT INTO programs(id,name) VALUES(1,'Informatik (B. Sc.)');
		INSERT INTO program_versions(program_id,name) VALUES(1,'2017')`)
	for year := 2020; year <= 2044; year++ {
		fixtureExec(t, db, "INSERT INTO program_versions(program_id,name) VALUES(1,?)", fmt.Sprint(year))
	}
	seedPublicRefs(t, db)
	program := publicRef(t, db, "programs", "1")
	status, body, _ := b.get("/admin/regulations?search=20&program=Informatik&degree=bachelor")
	if status != 200 || !strings.Contains(body, "26 Prüfungsordnungen gefunden") || !strings.Contains(body, html.EscapeString("/admin/regulations?degree=bachelor&page=2&program=Informatik&search=20")) {
		t.Fatal("list or pagination context missing")
	}
	b.expectGet("/admin/regulations?degree=bachelor&page=2&program=Informatik&search=20", 200, hasText("BPO_IN_2023.pdf"), hasText("MHB_2023_IN_BA.pdf"))
	b.expectGet("/admin/regulations?page=3", 404)
	b.expectGet(urls.AdminRegulation(program, "2023"), 200, hasText("Änderungssatzungen"), hasText("Rahmenprüfungsordnung"), hasText("09.10.2026"))
	b.expectGet(urls.AdminRegulation(program, "2017"), 200, hasText("noch keine geprüften Dokumentlinks"), lacksText("BPO_IN_2023.pdf"))
	b.expectGet(urls.AdminRegulation(program, "2099"), 404)
	setFixtureRole(t, db, 900, "editor")
	b.expectGet(urls.AdminRegulation(program, "2023"), 200)
}
