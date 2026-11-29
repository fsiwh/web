package controller

import (
	"errors"
	"net/http"
	"slices"

	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/model"
	"github.com/fachschaftinformatik/web/view"
)

func (c *Handler) adminCurriculumPage(w http.ResponseWriter, title, section, sectionTitle, viewName string, fn func(*view.AdminPage)) {
	session := w.(*sessionResponse).session
	admin := &view.AdminPage{Section: section, SectionTitle: sectionTitle, View: viewName, ReviewerOnly: !session.CanAdmin()}
	fn(admin)
	c.render(w, "admin", false, view.Page{Title: title, Active: "admin", Admin: admin})
}

func (c *Handler) AdminPrograms(w http.ResponseWriter, r *http.Request) {
	items, err := c.exams.Programs(r.Context())
	if err != nil {
		c.serverError(w, err)
		return
	}
	c.adminCurriculumPage(w, "Studiengänge", "programs", "Studiengänge", "programs", func(a *view.AdminPage) {
		for _, p := range items {
			a.Programs = append(a.Programs, view.AdminProgramRow{Name: p.Name, Degree: p.Degree, URL: urls.AdminProgramsPath + "/" + p.ID + "/edit"})
		}
	})
}

func (c *Handler) EditAdminProgram(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var current model.StudyProgram
	if id != "" {
		items, err := c.exams.Programs(r.Context())
		if err != nil {
			c.serverError(w, err)
			return
		}
		idx := slices.IndexFunc(items, func(p model.StudyProgram) bool { return p.ID == id })
		if idx < 0 {
			c.notFound(w, r)
			return
		}
		current = items[idx]
	}
	errs, status := model.ValidationErrors{}, http.StatusOK
	if r.Method == http.MethodPost {
		current.Name, current.Degree = r.PostForm.Get("name"), r.PostForm.Get("degree")
		if _, err := c.exams.SaveProgram(r.Context(), w.(*sessionResponse).session.UserID, id, current.Name, current.Degree); err == nil {
			http.Redirect(w, r, urls.AdminProgramsPath, http.StatusSeeOther)
			return
		} else if errors.As(err, &errs) {
			status = http.StatusUnprocessableEntity
		} else {
			c.handleError(w, r, err)
			return
		}
	}
	title := "Studiengang hinzufügen"
	if id != "" {
		title = "Studiengang bearbeiten"
	}
	session := w.(*sessionResponse).session
	page := view.Page{Title: title, Active: "admin", Admin: &view.AdminPage{
		Section: "programs", SectionTitle: "Studiengänge", View: "form", Action: r.URL.Path, ReviewerOnly: !session.CanAdmin(),
		Fields: []view.AdminField{
			{ID: "name", Label: "Studiengang", Kind: "text", Value: current.Name, Error: errs["name"]},
			{ID: "degree", Label: "Abschluss", Kind: "radios", Error: errs["degree"], Options: []view.AdminOption{
				{Value: "Bachelor", Label: "Bachelor", Selected: current.Degree == "Bachelor"},
				{Value: "Master", Label: "Master", Selected: current.Degree == "Master"},
			}},
		},
	}}
	c.renderStatus(w, "admin", false, page, status)
}

func (c *Handler) AdminRegulations(w http.ResponseWriter, r *http.Request) {
	items, err := c.exams.Regulations(r.Context())
	if err != nil {
		c.serverError(w, err)
		return
	}
	c.adminCurriculumPage(w, "Prüfungsordnungen", "regulations", "Prüfungsordnungen", "regulations", func(a *view.AdminPage) {
		for _, reg := range items {
			a.Regulations = append(a.Regulations, view.AdminRegulationRow{
				Program: reg.ProgramName, Degree: reg.Degree, Year: reg.Year,
				POURL: reg.POURL, HandbookURL: reg.HandbookURL, Active: reg.Active,
				URL: urls.AdminRegulationsPath + "/" + reg.ID + "/edit",
			})
		}
	})
}

func (c *Handler) EditAdminRegulation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	programs, err := c.exams.Programs(r.Context())
	if err != nil {
		c.serverError(w, err)
		return
	}
	current := model.Regulation{Active: true}
	if id != "" {
		items, err := c.exams.Regulations(r.Context())
		if err != nil {
			c.serverError(w, err)
			return
		}
		idx := slices.IndexFunc(items, func(reg model.Regulation) bool { return reg.ID == id })
		if idx < 0 {
			c.notFound(w, r)
			return
		}
		current = items[idx]
	}
	errs, status := model.ValidationErrors{}, http.StatusOK
	if r.Method == http.MethodPost {
		current.ProgramID = r.PostForm.Get("program_id")
		current.Year = r.PostForm.Get("year")
		current.POURL = r.PostForm.Get("po_url")
		current.HandbookURL = r.PostForm.Get("handbook_url")
		current.Active = r.PostForm.Get("active") == "1"
		if _, err := c.exams.SaveRegulation(r.Context(), w.(*sessionResponse).session.UserID, id, current.ProgramID, current.Year, current.POURL, current.HandbookURL, current.Active); err == nil {
			http.Redirect(w, r, urls.AdminRegulationsPath, http.StatusSeeOther)
			return
		} else if errors.As(err, &errs) {
			status = http.StatusUnprocessableEntity
		} else {
			c.handleError(w, r, err)
			return
		}
	}
	progOpts := make([]view.AdminOption, 0, len(programs))
	for _, p := range programs {
		progOpts = append(progOpts, view.AdminOption{Value: p.ID, Label: p.Name + " (" + p.Degree + ")", Selected: p.ID == current.ProgramID})
	}
	title := "Prüfungsordnung hinzufügen"
	if id != "" {
		title = "Prüfungsordnung bearbeiten"
	}
	session := w.(*sessionResponse).session
	page := view.Page{Title: title, Active: "admin", Admin: &view.AdminPage{
		Section: "regulations", SectionTitle: "Prüfungsordnungen", View: "form", Action: r.URL.Path, ReviewerOnly: !session.CanAdmin(),
		Fields: []view.AdminField{
			{ID: "program_id", Label: "Studiengang", Kind: "select", Error: errs["program_id"], Options: progOpts},
			{ID: "year", Label: "Jahr (z. B. 2023)", Kind: "text", Value: current.Year, Error: errs["year"]},
			{ID: "po_url", Label: "Link zur Prüfungsordnung (optional)", Kind: "url", Value: current.POURL, Error: errs["po_url"]},
			{ID: "handbook_url", Label: "Link zum Modulhandbuch (optional)", Kind: "url", Value: current.HandbookURL, Error: errs["handbook_url"]},
			{ID: "active", Label: "Status", Kind: "radios", Options: []view.AdminOption{
				{Value: "1", Label: "Aktiv", Selected: current.Active},
				{Value: "0", Label: "Auslaufend", Selected: !current.Active},
			}},
		},
	}}
	c.renderStatus(w, "admin", false, page, status)
}

func (c *Handler) AdminModules(w http.ResponseWriter, r *http.Request) {
	items, err := c.exams.Modules(r.Context())
	if err != nil {
		c.serverError(w, err)
		return
	}
	c.adminCurriculumPage(w, "Module", "modules", "Module", "modules", func(a *view.AdminPage) {
		for _, m := range items {
			a.Modules = append(a.Modules, view.AdminModuleRow{Name: m.Name, Alias: m.Alias, Regulations: m.Labels, URL: urls.AdminModulesPath + "/" + m.ID + "/edit"})
		}
	})
}

func (c *Handler) EditAdminModule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	regs, err := c.exams.Regulations(r.Context())
	if err != nil {
		c.serverError(w, err)
		return
	}
	var current model.ModuleEntry
	if id != "" {
		items, err := c.exams.Modules(r.Context())
		if err != nil {
			c.serverError(w, err)
			return
		}
		idx := slices.IndexFunc(items, func(m model.ModuleEntry) bool { return m.ID == id })
		if idx < 0 {
			c.notFound(w, r)
			return
		}
		current = items[idx]
	}
	errs, status := model.ValidationErrors{}, http.StatusOK
	if r.Method == http.MethodPost {
		current.Name, current.Alias, current.RegulationIDs = r.PostForm.Get("name"), r.PostForm.Get("alias"), r.PostForm["regulation_id"]
		if _, err := c.exams.SaveModule(r.Context(), w.(*sessionResponse).session.UserID, id, current.Name, current.Alias, current.RegulationIDs); err == nil {
			http.Redirect(w, r, urls.AdminModulesPath, http.StatusSeeOther)
			return
		} else if errors.As(err, &errs) {
			status = http.StatusUnprocessableEntity
		} else {
			c.handleError(w, r, err)
			return
		}
	}
	regOpts := make([]view.AdminOption, 0, len(regs))
	for _, reg := range regs {
		regOpts = append(regOpts, view.AdminOption{
			Value:    reg.ID,
			Label:    reg.ProgramName + " (" + reg.Degree + ") · PO " + reg.Year,
			Selected: slices.Contains(current.RegulationIDs, reg.ID),
		})
	}
	title := "Modul hinzufügen"
	if id != "" {
		title = "Modul bearbeiten"
	}
	session := w.(*sessionResponse).session
	page := view.Page{Title: title, Active: "admin", Admin: &view.AdminPage{
		Section: "modules", SectionTitle: "Module", View: "form", Action: r.URL.Path, ReviewerOnly: !session.CanAdmin(),
		Fields: []view.AdminField{
			{ID: "name", Label: "Modulname", Kind: "text", Value: current.Name, Error: errs["name"]},
			{ID: "alias", Label: "Suchbegriffe / Alias (optional)", Kind: "text", Value: current.Alias, Error: errs["alias"]},
			{ID: "regulation_id", Label: "Prüfungsordnungen", Kind: "checkboxes", Error: errs["regulation_id"], Options: regOpts},
		},
	}}
	c.renderStatus(w, "admin", false, page, status)
}
