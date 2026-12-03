package controller

import (
	"net/http"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/view"
)

func (c *Handler) AuditEvents(w http.ResponseWriter, r *http.Request, a *view.AdminPage) {
	a.View, a.Page = "audit", requestedPage(r)
	list := c.audit.List
	if !w.(*sessionResponse).session.CanAdmin() {
		list = c.audit.EditorialList
	}
	query := r.URL.Query().Get("search")
	page, err := list(r.Context(), audit.Filter{
		Query:        query,
		Category:     audit.Category(r.URL.Query().Get("category")),
		Outcome:      audit.Outcome(r.URL.Query().Get("outcome")),
		EventMatches: view.MatchingAuditEvents(query),
	}, a.Page)
	if err != nil {
		c.serverError(w, err)
		return
	}
	if !c.validPageRange(w, r, page.Total, audit.PerPage) {
		return
	}
	a.Total, a.Pages = page.Total, max(1, (page.Total+audit.PerPage-1)/audit.PerPage)
	a.Query, a.AuditCategory, a.AuditOutcome = page.Filter.Query, string(page.Filter.Category), string(page.Filter.Outcome)
	for _, category := range page.Categories {
		a.AuditCategoryOptions = append(a.AuditCategoryOptions, view.AdminOption{
			Value:    string(category),
			Label:    view.AuditCategoryLabel(category),
			Selected: string(category) == a.AuditCategory,
		})
	}
	for _, outcome := range page.Outcomes {
		a.AuditOutcomeOptions = append(a.AuditOutcomeOptions, view.AdminOption{
			Value:    string(outcome),
			Label:    view.AuditOutcomeLabel(outcome),
			Selected: string(outcome) == a.AuditOutcome,
		})
	}
	for _, entry := range page.Entries {
		a.AuditEntries = append(a.AuditEntries, view.AuditEntry{
			OccurredAt: entry.OccurredAt,
			Event:      entry.Event,
			Category:   entry.Category,
			Outcome:    entry.Outcome,
			Reason:     entry.Reason,
			Decision:   entry.Decision,
			Field:      entry.Field,
			Entity:     entry.Entity,
			Actor:      view.AuditAccount{ID: entry.Actor.ID, Name: entry.Actor.Name, PublicID: entry.Actor.PublicID},
			User:       view.AuditAccount{ID: entry.User.ID, Name: entry.User.Name, PublicID: entry.User.PublicID},
			Content:    entry.Content,
			ContentURL: entry.ContentURL,
		})
	}
	c.adminRender(w, a.SectionTitle, a, http.StatusOK)
}
