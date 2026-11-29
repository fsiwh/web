package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/model"
	"github.com/fachschaftinformatik/web/view"
)

func (c *Handler) preferredExamsFilter(w http.ResponseWriter, r *http.Request) (model.ExamFilter, error) {
	filter := examsFilter(r)
	q := r.URL.Query()
	if q.Has("search") || q.Has("program") || q.Has("degree") || q.Has("version") {
		return filter, nil
	}
	session := w.(*sessionResponse).session
	if session == nil || !session.Authenticated {
		return filter, nil
	}
	preferred, err := c.exams.Settings(r.Context(), session.UserID)
	preferred.Query = filter.Query
	return preferred, err
}

func (c *Handler) ExamSettings(w http.ResponseWriter, r *http.Request) {
	user := w.(*sessionResponse).session.UserID
	account := r.URL.Path == urls.AccountStudiesPath
	if !account && r.Method == http.MethodPost && r.PostForm.Get("intent") == "submission-mail" {
		if err := c.exams.SaveSubmissionMailPreference(r.Context(), user, r.PostForm.Get("submission_mail") == "on"); err != nil {
			c.handleError(w, r, err)
			return
		}
		flash(w, "Deine E-Mail-Benachrichtigungen wurden gespeichert.")
		http.Redirect(w, r, "/exams/settings", http.StatusSeeOther)
		return
	}
	filter, err := c.exams.Settings(r.Context(), user)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	catalog, err := c.exams.CatalogOptions(r.Context())
	if err != nil {
		c.serverError(w, err)
		return
	}
	status := 200
	page := view.Page{Title: "Einstellungen für Lernmaterial", Active: "exams", Upload: view.UploadPage{Action: r.URL.Path}}
	if account {
		page.Title, page.Active = "Studium", "account"
		page.Preferences.Section = "studies"
	} else {
		page.Upload.SubmissionMail, page.Upload.CanReceiveSubmissionMail, err = c.exams.SubmissionMailPreference(r.Context(), user)
		if err != nil {
			c.handleError(w, r, err)
			return
		}
	}
	if r.Method == http.MethodPost {
		filter = model.ExamFilter{Programs: slices.DeleteFunc(r.PostForm["program"], func(value string) bool { return value == "" }), Degrees: r.PostForm["degree"], Versions: r.PostForm["version"]}
		if err := c.exams.SaveSettings(r.Context(), user, filter); err != nil {
			var fields model.ValidationErrors
			if !errors.As(err, &fields) {
				c.handleError(w, r, err)
				return
			}
			page.Upload.Errors = fields
			status = 422
		} else {
			if account {
				flash(w, "Deine Angaben zum Studium wurden gespeichert.")
				http.Redirect(w, r, urls.AccountPath, http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, "/exams", http.StatusSeeOther)
			return
		}
	}
	page.Upload.Programs, page.Upload.Degrees, page.Upload.Versions = examOptions(catalog, filter)
	c.renderStatus(w, "examsettings", false, page, status)
}

func examOptions(catalog model.Catalog, filter model.ExamFilter) (programs, degrees, versions []view.FilterOption) {
	programs = view.UploadOptions(catalog.Programs(), filter.Programs)
	degrees = view.UploadOptions(catalog.Degrees(), filter.Degrees)
	for i := range programs {
		programs[i].Label = catalog.ProgramLabel(programs[i].Name)
	}
	for i := range degrees {
		degrees[i].Label = model.DegreeLabel(degrees[i].Name)
	}
	return programs, degrees, view.UploadOptions(catalog.Versions(), filter.Versions)
}

func examsFilter(r *http.Request) model.ExamFilter {
	q := r.URL.Query()
	return model.ExamFilter{Query: q.Get("search"), Programs: slices.DeleteFunc(q["program"], func(value string) bool { return value == "" }), Versions: slices.DeleteFunc(q["version"], func(version string) bool { return version == "" }), Degrees: slices.DeleteFunc(q["degree"], func(value string) bool { return value == "" })}
}

func (c *Handler) Exams(w http.ResponseWriter, r *http.Request) {
	filter, err := c.preferredExamsFilter(w, r)
	if err != nil {
		c.serverError(w, err)
		return
	}
	pageNumber := requestedPage(r)
	catalog, total, err := c.exams.CatalogPage(r.Context(), filter, pageNumber, view.ExamsPageSize)
	if err != nil {
		c.serverError(w, err)
		return
	}
	filter = catalog.NormalizeFilter(filter)
	if !c.validPageRange(w, r, total, view.ExamsPageSize) {
		return
	}
	programs, degrees, versions := examOptions(catalog, filter)
	data := view.Page{
		Title: "Lernmaterial", Active: "exams",
		Exams: view.ExamsPage{Filter: filter, Programs: programs, Versions: versions, Degrees: degrees, Modules: mapRecords(catalog.ExamModules(), moduleView)},
	}

	data.Exams.Total = total
	data.Exams.Pages = max(1, (total+view.ExamsPageSize-1)/view.ExamsPageSize)
	data.Exams.Page = min(pageNumber, data.Exams.Pages)
	data.CanonicalURL = data.Exams.PageURL(data.Exams.Page)
	q := r.URL.Query()
	if q.Has("search") && q.Get("search") == "" || q.Has("program") && q.Get("program") == "" || q.Has("degree") && q.Get("degree") == "" || q.Has("version") && q.Get("version") == "" {
		http.Redirect(w, r, data.Exams.PageURL(data.Exams.Page), http.StatusSeeOther)
		return
	}

	if data.Exams.Pages > 1 {
		data.DocumentTitle = fmt.Sprintf("Lernmaterial (Seite %d von %d)", data.Exams.Page, data.Exams.Pages)
	}
	w.Header().Set("Vary", "HX-Request, HX-History-Restore-Request")
	fragment := r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true"
	c.render(w, "exams", fragment, data)
}

func (c *Handler) ExamsModule(w http.ResponseWriter, r *http.Request) {
	filter, err := c.preferredExamsFilter(w, r)
	if err != nil {
		c.serverError(w, err)
		return
	}

	module, total, err := c.exams.ModulePage(r.Context(), r.PathValue("module"), filter, requestedPage(r), 20)
	if errors.Is(err, model.ErrNotFound) {
		c.notFound(w, r)
		return
	}
	if err != nil {
		c.serverError(w, err)
		return
	}
	presented := moduleView(module)
	session := w.(*sessionResponse).session
	for i, exam := range module.Exams {
		if session != nil {
			presented.Exams[i].CanRevise = exam.CanRevise(session.UserID, session.Role)
		}
	}
	page := view.ExamsPage{Module: &presented, Filter: filter, ListPagination: listPagination(r, total, 20)}
	if !c.validPageRange(w, r, total, 20) {
		return
	}
	effective, err := url.Parse(page.SearchURL())
	if err != nil {
		c.serverError(w, err)
		return
	}
	page.ListPagination.Query = effective.Query()
	c.render(w, "module", false, view.Page{Title: module.Title, Active: "exams", Exams: page, CanonicalURL: page.ListPagination.PageURL(page.ListPagination.Page)})
}

func requestedPage(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	return max(1, n)
}

func listPagination(r *http.Request, total, size int, keys ...string) view.ListPagination {
	pages := max(1, (total+size-1)/size)
	query := url.Values{}
	for _, key := range keys {
		for _, value := range r.URL.Query()[key] {
			if value != "" {
				query.Add(key, value)
			}
		}
	}
	return view.ListPagination{Page: min(requestedPage(r), pages), Pages: pages, Total: total, Path: r.URL.Path, Query: query}
}
