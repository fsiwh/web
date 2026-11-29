package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"

	"github.com/fachschaftinformatik/web/model"
	"github.com/fachschaftinformatik/web/view"
)

func (c *Handler) adminRender(w http.ResponseWriter, title string, a *view.AdminPage, status int) {
	a.CanResendConfirmation = a.User != nil && !a.User.Verified
	a.ReviewerOnly = !w.(*sessionResponse).session.CanAdmin()
	p := view.Page{Title: title, Active: "admin", Admin: a}
	if a.View == "users" && a.Pages > 1 {
		p.DocumentTitle = fmt.Sprintf("Benutzerkonten – Seite %d von %d", a.Page, a.Pages)
	}
	if a.View == "audit" && a.Pages > 1 {
		p.DocumentTitle = fmt.Sprintf("Aktivitäten – Seite %d von %d", a.Page, a.Pages)
	}
	if a.HasErrors() {
		p.DocumentTitle = "Fehler: " + title
	}
	c.renderStatus(w, "admin", false, p, status)
}

func (c *Handler) notFound(w http.ResponseWriter, _ *http.Request) {
	c.pageError(w, "Prüfe die Adresse. Wenn du einem Link auf unserer Website gefolgt bist, gib uns bitte Bescheid.", http.StatusNotFound)
}

func (c *Handler) pageError(w http.ResponseWriter, message string, status int) {
	title := "Die Anfrage konnte nicht verarbeitet werden"
	switch status {
	case http.StatusNotFound:
		title = "Seite nicht gefunden"
	case http.StatusForbidden:
		title = "Zugriff nicht möglich"
	case http.StatusInternalServerError, http.StatusServiceUnavailable:
		title = "Der Dienst ist gerade nicht verfügbar"
	}
	w.Header().Set("Cache-Control", "no-store")
	c.renderStatus(w, "error", false, view.Page{Title: title, Active: "error", Message: message}, status)
}

type Handler struct {
	feedbackMail  PageFeedbackSender
	buildVersion  string
	buildRevision string
	organization  *model.OrganizationStore
	router        http.Handler
	views         *view.Renderer
	members       *model.Members
	meetings      *model.Meetings
	identity      *model.Users
	secureCookies bool
	exams         *model.Exams
	posts         *model.Posts
	media         *model.Media
	events        *model.Events
	audit         *audit.Store
	ready         func(context.Context) error
}

type Services struct {
	Models        *model.Store
	FeedbackMail  PageFeedbackSender
	BuildVersion  string
	BuildRevision string
	Audit         *audit.Store
	Ready         func(context.Context) error
}

func New(services Services, secureCookies bool) (*Handler, error) {
	m := services.Models
	if m == nil || m.Organization == nil || m.Users == nil || m.Exams == nil || m.Members == nil || m.Meetings == nil || m.Posts == nil || m.Media == nil || m.Events == nil || services.Audit == nil {
		return nil, errors.New("application services are incomplete")
	}
	views, err := view.NewRenderer()
	if err != nil {
		return nil, err
	}
	c := &Handler{feedbackMail: services.FeedbackMail, buildVersion: services.BuildVersion, buildRevision: services.BuildRevision, views: views, secureCookies: secureCookies, organization: m.Organization,
		identity: m.Users, exams: m.Exams, members: m.Members,
		meetings: m.Meetings, posts: m.Posts, media: m.Media, events: m.Events, audit: services.Audit, ready: services.Ready}
	c.router = c.routes()
	return c, nil
}

func (c *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Content-Security-Policy", "base-uri 'none'; object-src 'none'; frame-ancestors 'self'; form-action 'self'")
	c.router.ServeHTTP(w, r)
}

func (c *Handler) render(w http.ResponseWriter, page string, fragment bool, data view.Page) {
	c.renderStatus(w, page, fragment, data, http.StatusOK)
}

func (c *Handler) serverError(w http.ResponseWriter, err error) {
	log.Printf("Request failed: %v", err)
	c.pageError(w, "Versuche es später erneut. Deine Anfrage konnte nicht abgeschlossen werden.", http.StatusInternalServerError)
}

type appHandler func(http.ResponseWriter, *http.Request) error

func (c *Handler) handle(fn appHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			c.handleError(w, r, err)
		}
	}
}

func (c *Handler) handleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		c.notFound(w, r)
	case errors.Is(err, model.ErrForbidden):
		c.pageError(w, "Du hast keine Berechtigung für diese Aktion.", http.StatusForbidden)
	case errors.Is(err, model.ErrConflict):
		c.pageError(w, model.ErrConflict.Error(), http.StatusConflict)
	case errors.Is(err, model.ErrStorage):
		c.pageError(w, "Die Dateien konnten nicht gespeichert oder geladen werden. Versuche es später erneut.", http.StatusServiceUnavailable)
	default:
		c.serverError(w, err)
	}
}

func (c *Handler) preparePage(w http.ResponseWriter, fragment bool, data view.Page, status int) view.Page {
	data.BuildVersion = c.buildVersion
	data.BuildRevision = c.buildRevision
	if response, ok := w.(*sessionResponse); ok {
		data.ShowCookieNotice = response.showCookieNotice
		if data.CanonicalURL == "" {
			data.CanonicalURL = response.canonicalURL
		}
		if session := response.session; session != nil {
			data.SignedIn, data.CSRF, data.CanAdmin = session.Authenticated, session.CSRF, session.CanReview()
			if data.SignedIn {
				data.SessionDeadline = session.Deadline().UnixMilli()
				data.SessionAbsolute = session.Expires.UnixMilli()
				data.SessionNow = time.Now().UnixMilli()
			}
		}
	}
	if status != http.StatusOK || fragment {
		data.CanonicalURL = ""
	}
	if c.organization != nil {
		data.Organization = c.organization.Current()
	}
	if data.Feedback.Path == "" {
		if u, err := url.Parse(data.CanonicalURL); err == nil {
			data.Feedback.Path = u.EscapedPath()
		}
	}
	if c.identity != nil {
		domains := c.identity.Domains()
		data.RegistrationDomains = view.DomainLabels(domains.Registration)
		data.AccountDomains = view.DomainLabels(domains.Accounts)
	}
	if c.members != nil {
		for _, role := range c.members.Roles("board") {
			if role.ID == data.Organization.ChairRole {
				data.ChairEmail = role.Email
			}
		}
		for _, role := range c.members.Roles("departments") {
			if role.ID == data.Organization.PublicityRole {
				data.PublicityEmail = role.Email
			}
		}
	}
	if status == http.StatusUnprocessableEntity {
		if data.DocumentTitle == "" {
			data.DocumentTitle = data.Title
		}
		if !strings.HasPrefix(data.DocumentTitle, "Fehler: ") {
			data.DocumentTitle = "Fehler: " + data.DocumentTitle
		}
	}
	return data
}

func (c *Handler) renderStatus(w http.ResponseWriter, page string, fragment bool, data view.Page, status int) {
	data = c.preparePage(w, fragment, data, status)
	var html bytes.Buffer
	if err := c.views.Render(&html, page, fragment, data); err != nil {
		log.Printf("Render %s: %v", page, err)
		http.Error(w, "Die Seite konnte nicht geladen werden.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = html.WriteTo(w)
}

func ptr[T any](value T) *T { return &value }
