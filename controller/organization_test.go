package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestOrganizationIdentityFormPublishesChanges(t *testing.T) {
	c, _ := testApplication(t)
	server := httptest.NewServer(c)
	defer server.Close()
	b := newAdminBrowser(t, server)
	const path = "/admin/settings/identity"
	if status, _, h := b.get(path); status != http.StatusSeeOther || h.Get("Location") != "/login" {
		t.Fatalf("anonymous settings = %d, %s", status, h.Get("Location"))
	}
	b.useSession(contentSession(t, c, 900))
	before := c.organization.Current()
	form := url.Values{"ShortName": {before.ShortName}, "FormalName": {before.FormalName}, "Institution": {before.Institution}}
	if status, _, _ := b.post(path, form); status != http.StatusForbidden {
		t.Fatalf("settings without CSRF = %d", status)
	}
	form.Set("csrf", b.csrf)
	if status, body, _ := b.post(path, form); status != http.StatusUnprocessableEntity || !strings.Contains(body, `href="#Name"`) || !strings.Contains(body, before.Institution) {
		t.Fatalf("invalid settings = %d, want linked error and retained input", status)
	}
	form.Set("Name", "Updated Council")
	if status, _, h := b.post(path, form); status != http.StatusSeeOther || h.Get("Location") != "/admin/settings" {
		t.Fatalf("saved settings = %d, %s", status, h.Get("Location"))
	}
	if status, body, _ := b.get("/"); status != http.StatusOK || !strings.Contains(body, "Updated Council") {
		t.Fatalf("updated identity not shown on home page: %d", status)
	}
}

func TestLegalFormKeepsRevisionDateReadOnly(t *testing.T) {
	c, _ := testApplication(t)
	server := httptest.NewServer(c)
	defer server.Close()
	b := newAdminBrowser(t, server)
	b.useSession(contentSession(t, c, 900))
	const path = "/admin/settings/legal"
	if status, body, _ := b.get(path); status != http.StatusOK || strings.Contains(body, `name="LegalUpdated`) || !strings.Contains(body, `name="RegulationLinksURL"`) || strings.Contains(body, `name="RegulationLinksTitle"`) {
		t.Fatalf("legal form = %d, want editable URLs and read-only dates and titles", status)
	}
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
	if status, _, _ := b.post(path, values); status != http.StatusSeeOther {
		t.Fatalf("legal form save = %d", status)
	}
	got := c.organization.Current()
	if got.LegalUpdated == "1900-01-01" || len(got.RegulationLinks) != len(d.RegulationLinks) || got.RegulationLinks[0].Title != d.RegulationLinks[0].Title || got.RegulationLinks[0].URL != updatedURL {
		t.Fatal("legal form changed protected fields or lost the submitted URL")
	}
}

func TestMasterDataTaskListReflectsSavedEntries(t *testing.T) {
	c, _ := testApplication(t)
	server := httptest.NewServer(c)
	defer server.Close()
	b := newAdminBrowser(t, server)
	b.useSession(contentSession(t, c, 900))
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
