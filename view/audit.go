package view

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/urls"
)

type AuditAccount struct {
	ID             int64
	Name, PublicID string
}

func (a AuditAccount) Label() string {
	if a.Name != "" {
		return a.Name
	}
	if a.ID != 0 {
		return fmt.Sprintf("Gelöschtes Konto (%d)", a.ID)
	}
	return "–"
}

func (a AuditAccount) URL() string {
	if a.PublicID == "" {
		return ""
	}
	return urls.AdminUser(a.PublicID)
}

type AuditEntry struct {
	OccurredAt          string
	Event               audit.Event
	Category            audit.Category
	Outcome             audit.Outcome
	Reason              string
	Decision            string
	Field               string
	Entity              string
	Actor, User         AuditAccount
	Content, ContentURL string
}

func (e AuditEntry) TimeLabel() string {
	date, clock := ScheduleFields(e.OccurredAt)
	return date + ", " + clock
}

func (e AuditEntry) Account() AuditAccount {
	if e.User.ID != 0 {
		return e.User
	}
	return e.Actor
}

func (e AuditEntry) HasSeparateActor() bool {
	return e.Actor.ID != 0 && e.User.ID != 0 && e.Actor.ID != e.User.ID
}

func (e AuditEntry) EventLabel() string   { return AuditEventLabel(e.Event) }
func (e AuditEntry) OutcomeLabel() string { return AuditOutcomeLabel(e.Outcome) }

var auditCategoryLabels = map[audit.Category]string{
	audit.CategoryAccount: "Konto",
	audit.CategoryAccess:  "Zugriff & Sitzung",
	audit.CategoryContent: "Inhalte",
	audit.CategoryExams:   "Klausuren",
}

var auditOutcomeLabels = map[audit.Outcome]string{
	audit.OutcomeSuccess: "Erfolgreich",
	audit.OutcomePending: "Ausstehend",
	audit.OutcomeDenied:  "Verweigert",
	audit.OutcomeFailure: "Fehlgeschlagen",
}

var auditEventLabels = map[audit.Event]string{
	audit.EventAccountLogin:              "Anmeldung",
	audit.EventAccountLogout:             "Abmeldung",
	audit.EventAccountRegister:           "Registrierung",
	audit.EventAccountVerification:       "E-Mail-Bestätigung",
	audit.EventAccountPasswordReset:      "Passwort zurücksetzen",
	audit.EventAccountInvitationAccepted: "Einladung angenommen",
	audit.EventAccountUpdated:            "Konto bearbeitet",

	audit.EventAccessDenied:   "Zugriff verweigert",
	audit.EventSessionRevoked: "Sitzung beendet",

	audit.EventContentNewsSaved:        "Nachricht gespeichert",
	audit.EventContentDiscussionSaved:  "Diskussion gespeichert",
	audit.EventContentCommentEdited:    "Kommentar bearbeitet",
	audit.EventContentEventSaved:       "Veranstaltung gespeichert",
	audit.EventContentMeetingPublished: "Sitzungsdokument veröffentlicht",
	audit.EventContentPhotoVisibility:  "Fotosichtbarkeit geändert",
	audit.EventContentMemberSaved:      "Teamprofil bearbeitet",
	audit.EventContentFunctionSaved:    "Funktion gespeichert",
	audit.EventContentSettingsSaved:    "Stammdaten gespeichert",

	audit.EventExamSubmitted:         "Einreichung eingegangen",
	audit.EventExamReviewed:          "Einreichung geprüft",
	audit.EventExamSubmissionEdited:  "Einreichung bearbeitet",
	audit.EventExamDraftSaved:        "Entwurf gespeichert",
	audit.EventExamDocumentAccessed:  "Dokumentzugriff",
	audit.EventExamSettingsSaved:     "Klausureinstellungen gespeichert",
	audit.EventExamCurriculumSaved:   "Studienstruktur gespeichert",
	audit.EventExamCurriculumDeleted: "Studienstruktur gelöscht",
}

var auditReasonLabels = map[string]string{
	"incorrect_password":      "Falsches Passwort",
	"account_not_found":       "Konto unbekannt",
	"invalid_email":           "Ungültige E-Mail",
	"invalid_form":            "Ungültige Eingabe",
	"inactive":                "Konto inaktiv",
	"unverified":              "E-Mail nicht bestätigt",
	"email_exists":            "E-Mail bereits vergeben",
	"invalid_link":            "Ungültiger Link",
	"invalid_or_expired_link": "Link ungültig oder abgelaufen",
	"login_required":          "Anmeldung erforderlich",
	"insufficient_role":       "Keine Berechtigung",
	"csrf_rejected":           "Formularprüfung fehlgeschlagen",
	"password_reset":          "Passwort zurückgesetzt",
	"password_changed":        "Passwort geändert",
	"invitation_accepted":     "Einladung angenommen",
	"account_access_revoked":  "Zugang entzogen",
	"invalid_expiry":          "Sitzung ungültig",
	"verification_queued":     "Bestätigung versendet",
	"mail_queued":             "E-Mail vorgemerkt",
}

var auditDecisionLabels = map[string]string{
	"approved": "Freigegeben",
	"rejected": "Abgelehnt",
}

var auditFieldLabels = map[string]string{
	"name":     "Name",
	"email":    "E-Mail-Adresse",
	"password": "Passwort",
}

var auditEntityLabels = map[string]string{
	"program":    "Studiengang",
	"regulation": "Prüfungsordnung",
	"module":     "Modul",
}

func AuditCategoryLabel(category audit.Category) string {
	if label, ok := auditCategoryLabels[category]; ok {
		return label
	}
	return "Sonstiges"
}

func AuditEventLabel(event audit.Event) string {
	if label, ok := auditEventLabels[event]; ok {
		return label
	}
	return "Aktivität"
}

func AuditOutcomeLabel(outcome audit.Outcome) string {
	if label, ok := auditOutcomeLabels[outcome]; ok {
		return label
	}
	return "Unbekannt"
}

func MatchingAuditEvents(query string) []audit.Event {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var matches []audit.Event
	for _, meta := range audit.AllEvents() {
		if strings.Contains(strings.ToLower(AuditEventLabel(meta.Event)), q) ||
			strings.Contains(strings.ToLower(AuditCategoryLabel(meta.Category)), q) {
			matches = append(matches, meta.Event)
		}
	}
	return matches
}

func (e AuditEntry) DetailLabel() string {
	var parts []string
	if label, ok := auditEntityLabels[e.Entity]; ok {
		parts = append(parts, label)
	}
	if label, ok := auditFieldLabels[e.Field]; ok {
		parts = append(parts, label)
	}
	if label, ok := auditDecisionLabels[e.Decision]; ok {
		parts = append(parts, label)
	}
	if label, ok := auditReasonLabels[e.Reason]; ok {
		parts = append(parts, label)
	}
	return strings.Join(parts, " · ")
}

func (e AuditEntry) OutcomeColour() string {
	switch e.Outcome {
	case audit.OutcomeSuccess:
		return "green"
	case audit.OutcomePending:
		return "blue"
	case audit.OutcomeDenied:
		return "orange"
	case audit.OutcomeFailure:
		return "red"
	default:
		return "grey"
	}
}

func (a AdminPage) AuditPagination() ListPagination {
	q := url.Values{}
	if a.Query != "" {
		q.Set("search", a.Query)
	}
	if a.AuditCategory != "" {
		q.Set("category", a.AuditCategory)
	}
	if a.AuditOutcome != "" {
		q.Set("outcome", a.AuditOutcome)
	}
	return ListPagination{Page: a.Page, Pages: a.Pages, Total: a.Total, Path: urls.AdminAuditPath, Query: q}
}

func (a AdminPage) AuditFiltersActive() bool {
	return a.Query != "" || a.AuditCategory != "" || a.AuditOutcome != ""
}
