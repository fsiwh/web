package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
)

func (s *Exams) CatalogPage(ctx context.Context, f ExamFilter, page, size int) (Catalog, int, error) {
	return s.catalogPage(ctx, f, page, size, "")
}

func (s *Exams) ModulePage(ctx context.Context, id string, f ExamFilter, page, size int) (Module, int, error) {
	c, total, err := s.catalogPage(ctx, f, page, size, id)
	if err != nil {
		return Module{}, 0, err
	}
	m, _ := c.FindModule(id)
	return m, total, nil
}

func (s *Exams) catalogPage(ctx context.Context, f ExamFilter, page, size int, moduleID string) (Catalog, int, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, 0, err
	}
	defer tx.Rollback()
	queries := database.New(tx)
	result := Catalog{modules: []Module{}}
	if err := result.loadPrograms(ctx, tx); err != nil {
		return result, 0, err
	}
	f = result.NormalizeFilter(f)
	var moduleTitle string
	if moduleID != "" {
		internalID, err := resolveIntID(ctx, tx, "modules", moduleID)
		if err != nil {
			return result, 0, err
		}
		moduleTitle, err = queries.ExamModuleTitle(ctx, internalID)
		if errors.Is(err, sql.ErrNoRows) {
			return result, 0, ErrNotFound
		}
		if err != nil {
			return result, 0, err
		}
		result.modules = append(result.modules, Module{ID: moduleID, Title: moduleTitle})
	}
	ids, err := queries.ExamCatalogPrograms(ctx)
	if err != nil {
		return result, 0, err
	}
	for _, id := range ids {
		q := result.qualifications[id]
		result.programs = appendUnique(result.programs, q.program)
		result.degrees = appendUnique(result.degrees, q.degree)
	}
	versions, err := queries.ExamCatalogVersions(ctx)
	if err != nil {
		return result, 0, err
	}
	for _, version := range versions {
		result.versions = appendUnique(result.versions, version)
	}
	params := database.ExamCatalogPageParams{
		Page: int64(max(1, page)), PageSize: int64(min(100, max(1, size))),
		ModuleTitle: moduleTitle, Search: strings.ToLower(strings.TrimSpace(f.Query)),
		ProgramIds: "[]", Degrees: filterJSON(f.Degrees), Versions: filterJSON(f.Versions),
	}
	if moduleID != "" {
		params.ByDocument = 1
	}
	if len(f.Programs) > 0 && !slices.Contains(f.Programs, "all") {
		ids := result.legacyPrograms(f)
		if len(ids) == 0 {
			ids = []string{"-1"}
		}
		params.ProgramIds = filterJSON(ids)
	}
	rows, err := queries.ExamCatalogPage(ctx, params)
	if err != nil {
		return result, 0, err
	}
	total := 0
	for _, row := range rows {
		total = int(row.Total)
		date, err := parseExamDate(row.ExamDate)
		if err != nil {
			return result, 0, fmt.Errorf("exam document %d: %w", row.ID, err)
		}
		program := row.ProgramName
		if row.ExplicitDegree == "" {
			program, _ = ProgramName(program)
		}
		e := Exam{Title: row.Title, Program: program, Version: row.Version, Date: date.Format("2006-01-02"), Bytes: row.Nbytes,
			OwnerID: row.OwnerID, Degree: DegreeLabel(row.Degree), ProgramID: result.qualifications[row.ProgramID].program}
		if row.Comment != nil {
			e.Description = *row.Comment
		}
		e.ID, err = lookupID(ctx, tx, "documents", row.ID)
		if err != nil {
			return result, 0, err
		}
		e.ModuleID, err = lookupID(ctx, tx, "modules", row.ModuleID)
		if err != nil {
			return result, 0, err
		}
		e.Assignments = []Assignment{{ModuleID: e.ModuleID, ProgramID: e.ProgramID, Version: e.Version, Title: e.Title, Program: e.Program, Degree: e.Degree}}
		result.exams = append(result.exams, e)
		if !slices.ContainsFunc(result.modules, func(m Module) bool { return m.Title == e.Title }) {
			result.modules = append(result.modules, Module{ID: e.ModuleID, Title: e.Title})
		}
	}
	result.sortFilters()
	if err := tx.Commit(); err != nil {
		return result, 0, err
	}
	return result, total, nil
}

func filterJSON(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(values)
	return string(data)
}
