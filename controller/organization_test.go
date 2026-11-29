package controller

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestOrganizationIdentityFormPublishesChanges(t *testing.T) {
	c, _ := testApplication(t)
	b := serveBrowser(t, c)
	const path = "/admin/settings/identity"
	b.signInAs(900)
	before := c.organization.Current()
	form := url.Values{"ShortName": {before.ShortName}, "FormalName": {before.FormalName}, "Institution": {before.Institution}}
	form.Set("csrf", b.csrf)
	b.expectPost(path, form, http.StatusUnprocessableEntity, hasText(`href="#Name"`), hasText(before.Institution))
	form.Set("Name", "Updated Council")
	b.expectPost(path, form, http.StatusSeeOther, headerIs("Location", "/admin/settings"))
	b.expectGet("/", http.StatusOK, hasText("Updated Council"))
}

func TestLegalFormKeepsRevisionDateReadOnly(t *testing.T) {
	c, _ := testApplication(t)
	b := serveBrowser(t, c)
	b.signInAs(900)
	const path = "/admin/settings/legal"
	b.expectGet(path, http.StatusOK, lacksText(`name="LegalUpdated`), hasText(`name="RegulationLinksURL"`), lacksText(`name="RegulationLinksTitle"`))
	d := c.organization.Current()
	const updatedURL = "https://example.invalid/statute.pdf"
	values := url.Values{
		"csrf": {b.csrf}, "HostingName": {d.HostingName}, "HostingURL": {d.HostingURL},
		"PrivacyURL": {d.PrivacyURL}, "SupervisionName": {d.SupervisionName}, "SupervisionURL": {d.SupervisionURL},
		"PrivacyAuthorityName": {d.PrivacyAuthorityName}, "PrivacyAuthorityURL": {d.PrivacyAuthorityURL},
		"LegalUpdated": {"1900-01-01"},
	}
	for _, link := range d.RegulationLinks {
		values.Add("RegulationLinksURL", link.URL)
	}
	values["RegulationLinksURL"][0] = updatedURL
	b.expectPost(path, values, http.StatusSeeOther)
	got := c.organization.Current()
	if got.LegalUpdated == "1900-01-01" || len(got.RegulationLinks) != len(d.RegulationLinks) || got.RegulationLinks[0].Title != d.RegulationLinks[0].Title || got.RegulationLinks[0].URL != updatedURL {
		t.Fatal("legal form changed protected fields or lost the submitted URL")
	}
}

func TestMasterDataTaskListReflectsSavedEntries(t *testing.T) {
	c, _ := testApplication(t)
	b := serveBrowser(t, c)
	b.signInAs(900)
	original := c.organization.Current()
	d := original
	d.Office, d.ChairRole, d.PublicityRole = "", "", ""
	d.SocialLinks, d.ElectionLinks, d.RegulationLinks = nil, nil, nil
	if fields, err := c.organization.Save(t.Context(), 900, d); err != nil || len(fields) != 0 {
		t.Fatal("cannot save optional missing entries", fields, err)
	}
	check := func(incomplete bool) {
		t.Helper()
		status, body, _ := b.get("/admin/settings")
		if status != 200 || !strings.Contains(body, `class="govuk-task-list"`) {
			t.Fatal("missing task list")
		}
		for _, id := range []string{"identity"} {
			if !htmlContains(body, `id="stammdaten-`+id+`-status">Vollständig`) {
				t.Fatalf("%s should be complete", id)
			}
		}
		for _, id := range []string{"contact", "legal", "links"} {
			marker := `id="stammdaten-` + id + `-status">`
			if incomplete {
				marker += `<strong class="govuk-tag govuk-tag--blue">Unvollständig`
			} else {
				marker += "Vollständig"
			}
			if !htmlContains(body, marker) {
				t.Fatalf("incorrect saved completeness for %s", id)
			}
		}
		if incomplete && (!htmlContains(body, "Fehlend oder ungültig: Funktion für den Vorsitz") || !htmlContains(body, "Soziale Kanäle, Wahlen und Selbstverwaltung") || !htmlContains(body, "Fehlend oder ungültig: Satzungen und Ordnungen")) {
			t.Fatal("missing entries are not identified")
		}
	}
	check(true)
	b.get("/admin/settings/contact")
	check(true)
	if fields, err := c.organization.Save(t.Context(), 900, original); err != nil || len(fields) != 0 {
		t.Fatal(fields, err)
	}
	check(false)
}
