package model

import (
	"context"
	"database/sql"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
)

type StudyProgram struct{ ID, Name, Degree string }

type Regulation struct {
	ID, ProgramID, ProgramName, Degree, Year, POURL, HandbookURL string
	Active                                                       bool
}

type ModuleEntry struct {
	ID, Name, Alias string
	RegulationIDs   []string
	Labels          []string
}

func validOptionalURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func validYear(v string) bool {
	n, err := strconv.Atoi(v)
	return len(v) == 4 && err == nil && n >= 1990 && n <= 2100
}

func (s *Exams) upsertEntity(ctx context.Context, actorID int64, ns, id, entity string, fn func(*sql.Tx, *database.Queries, int64, bool) error) (string, error) {
	pubID, err := withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (string, error) {
		if err := requireReviewer(ctx, tx, actorID); err != nil {
			return "", err
		}
		if id == "" {
			nextID, err := publicid.NextInteger(ctx, tx, ns)
			if err != nil {
				return "", err
			}
			if err := fn(tx, q, nextID, true); err != nil {
				return "", err
			}
			return ensureIntID(ctx, tx, ns, nextID)
		}
		internal, err := resolveIntID(ctx, tx, ns, id)
		if err != nil {
			return "", err
		}
		if err := fn(tx, q, internal, false); err != nil {
			return "", err
		}
		return id, nil
	})
	if err == nil {
		audit.Audit(ctx, audit.EventExamCurriculumSaved, audit.OutcomeSuccess, actorID, slog.String("entity", entity), slog.String("id", pubID))
	}
	return pubID, err
}

func (s *Exams) deleteEntity(ctx context.Context, actorID int64, ns, id, entity string, del func(*database.Queries, int64) (int64, error)) error {
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if err := requireReviewer(ctx, tx, actorID); err != nil {
			return err
		}
		internal, err := resolveIntID(ctx, tx, ns, id)
		if err != nil {
			return err
		}
		return requireOneRow(del(q, internal))
	}); err != nil {
		return err
	}
	audit.Audit(ctx, audit.EventExamCurriculumDeleted, audit.OutcomeSuccess, actorID, slog.String("entity", entity), slog.String("id", id))
	return nil
}

func (s *Exams) Programs(ctx context.Context) ([]StudyProgram, error) {
	rows, err := s.q.ListPrograms(ctx)
	if err != nil {
		return nil, err
	}
	res := make([]StudyProgram, 0, len(rows))
	for _, r := range rows {
		id, err := lookupID(ctx, s.db, "programs", r.ID)
		if err != nil {
			return nil, err
		}
		res = append(res, StudyProgram{ID: id, Name: r.Name, Degree: r.Degree})
	}
	return res, nil
}

func (s *Exams) SaveProgram(ctx context.Context, actorID int64, id, name, degree string) (string, error) {
	name, degree = strings.TrimSpace(name), DegreeLabel(strings.TrimSpace(degree))
	errs := ValidationErrors{}
	if name == "" {
		errs["name"] = "Gib einen Namen für den Studiengang ein."
	}
	if degree != "Bachelor" && degree != "Master" {
		errs["degree"] = "Wähle Bachelor oder Master aus."
	}
	if len(errs) > 0 {
		return "", errs
	}
	return s.upsertEntity(ctx, actorID, "programs", id, "program", func(_ *sql.Tx, q *database.Queries, internal int64, create bool) error {
		dup := ValidationErrors{"name": "Dieser Studiengang mit diesem Abschluss existiert bereits."}
		if create {
			if _, err := q.CreateProgram(ctx, database.CreateProgramParams{ID: internal, Name: name, Degree: degree}); err != nil {
				return dup
			}
			return nil
		}
		n, err := q.UpdateProgram(ctx, database.UpdateProgramParams{ID: internal, Name: name, Degree: degree})
		if err != nil {
			return dup
		}
		return requireOneRow(n, nil)
	})
}

func (s *Exams) DeleteProgram(ctx context.Context, actorID int64, id string) error {
	return s.deleteEntity(ctx, actorID, "programs", id, "program", func(q *database.Queries, internal int64) (int64, error) {
		return q.DeleteProgram(ctx, internal)
	})
}

func (s *Exams) Regulations(ctx context.Context) ([]Regulation, error) {
	rows, err := s.q.ListRegulations(ctx)
	if err != nil {
		return nil, err
	}
	res := make([]Regulation, 0, len(rows))
	for _, r := range rows {
		id, err := ensureIntID(ctx, s.db, "regulations", r.ID)
		if err != nil {
			return nil, err
		}
		progID, err := lookupID(ctx, s.db, "programs", r.ProgramID)
		if err != nil {
			return nil, err
		}
		res = append(res, Regulation{
			ID: id, ProgramID: progID, ProgramName: r.ProgramName, Degree: r.Degree,
			Year: r.Year, POURL: r.PoUrl, HandbookURL: r.HandbookUrl, Active: r.Active != 0,
		})
	}
	return res, nil
}

func (s *Exams) SaveRegulation(ctx context.Context, actorID int64, id, programID, year, poURL, handbookURL string, active bool) (string, error) {
	year, poURL, handbookURL = strings.TrimSpace(year), strings.TrimSpace(poURL), strings.TrimSpace(handbookURL)
	errs := ValidationErrors{}
	if programID == "" {
		errs["program_id"] = "Wähle einen Studiengang aus."
	}
	if !validYear(year) {
		errs["year"] = "Gib eine vierstellige Jahreszahl ein."
	}
	if !validOptionalURL(poURL) {
		errs["po_url"] = "Gib eine gültige URL für die Prüfungsordnung ein."
	}
	if !validOptionalURL(handbookURL) {
		errs["handbook_url"] = "Gib eine gültige URL für das Modulhandbuch ein."
	}
	if len(errs) > 0 {
		return "", errs
	}
	var activeFlag int64
	if active {
		activeFlag = 1
	}
	return s.upsertEntity(ctx, actorID, "regulations", id, "regulation", func(tx *sql.Tx, q *database.Queries, internal int64, create bool) error {
		progInternal, err := resolveIntID(ctx, tx, "programs", programID)
		if err != nil {
			return ValidationErrors{"program_id": "Wähle einen gültigen Studiengang aus."}
		}
		dup := ValidationErrors{"year": "Diese Prüfungsordnung existiert bereits."}
		if create {
			if _, err := q.CreateRegulation(ctx, database.CreateRegulationParams{ID: internal, ProgramID: progInternal, Year: year, PoUrl: poURL, HandbookUrl: handbookURL, Active: activeFlag}); err != nil {
				return dup
			}
			return nil
		}
		n, err := q.UpdateRegulation(ctx, database.UpdateRegulationParams{ID: internal, ProgramID: progInternal, Year: year, PoUrl: poURL, HandbookUrl: handbookURL, Active: activeFlag})
		if err != nil {
			return dup
		}
		return requireOneRow(n, nil)
	})
}

func (s *Exams) DeleteRegulation(ctx context.Context, actorID int64, id string) error {
	return s.deleteEntity(ctx, actorID, "regulations", id, "regulation", func(q *database.Queries, internal int64) (int64, error) {
		return q.DeleteRegulation(ctx, internal)
	})
}

func (s *Exams) Modules(ctx context.Context) ([]ModuleEntry, error) {
	rows, err := s.q.ListModules(ctx)
	if err != nil {
		return nil, err
	}
	links, err := s.q.ListAllRegulationModules(ctx)
	if err != nil {
		return nil, err
	}
	byModule := map[int64][]database.ListAllRegulationModulesRow{}
	for _, l := range links {
		byModule[l.ModuleID] = append(byModule[l.ModuleID], l)
	}
	res := make([]ModuleEntry, 0, len(rows))
	for _, r := range rows {
		id, err := lookupID(ctx, s.db, "modules", r.ID)
		if err != nil {
			return nil, err
		}
		entry := ModuleEntry{ID: id, Name: r.Name, Alias: r.Alias}
		for _, l := range byModule[r.ID] {
			regID, err := ensureIntID(ctx, s.db, "regulations", l.RegulationID)
			if err != nil {
				return nil, err
			}
			entry.RegulationIDs = append(entry.RegulationIDs, regID)
			label := l.ProgramName
			if l.Degree != "" {
				label += " (" + l.Degree + ")"
			}
			entry.Labels = append(entry.Labels, label+" · PO "+l.Year)
		}
		res = append(res, entry)
	}
	return res, nil
}

func (s *Exams) SaveModule(ctx context.Context, actorID int64, id, name, alias string, regulationIDs []string) (string, error) {
	name, alias = strings.TrimSpace(name), strings.TrimSpace(alias)
	if name == "" {
		return "", ValidationErrors{"name": "Gib einen Modulnamen ein."}
	}
	return s.upsertEntity(ctx, actorID, "modules", id, "module", func(tx *sql.Tx, q *database.Queries, internal int64, create bool) error {
		var regs []int64
		for _, regPub := range regulationIDs {
			regID, err := resolveIntID(ctx, tx, "regulations", regPub)
			if err != nil {
				return ValidationErrors{"regulation_id": "Wähle gültige Prüfungsordnungen aus."}
			}
			regs = append(regs, regID)
		}
		dup := ValidationErrors{"name": "Ein Modul mit diesem Namen existiert bereits."}
		if create {
			if _, err := q.CreateModule(ctx, database.CreateModuleParams{ID: internal, Name: name, Alias: alias}); err != nil {
				return dup
			}
		} else if n, err := q.UpdateModule(ctx, database.UpdateModuleParams{ID: internal, Name: name, Alias: alias}); err != nil {
			return dup
		} else if err := requireOneRow(n, nil); err != nil {
			return err
		}
		if err := q.ClearModuleRegulations(ctx, internal); err != nil {
			return err
		}
		for _, regID := range regs {
			if err := q.AddModuleRegulation(ctx, database.AddModuleRegulationParams{RegulationID: regID, ModuleID: internal}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Exams) DeleteModule(ctx context.Context, actorID int64, id string) error {
	return s.deleteEntity(ctx, actorID, "modules", id, "module", func(q *database.Queries, internal int64) (int64, error) {
		return q.DeleteModule(ctx, internal)
	})
}
