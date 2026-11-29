package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/fachschaftinformatik/web/internal/database"
)

type Assignment struct {
	ModuleID  string
	ProgramID string
	Version   string
	Title     string
	Program   string
	Degree    string
}

func checkPlacement(ctx context.Context, db database.DBTX, moduleID int64, version string) error {
	_, err := database.New(db).ExamCheckPlacement(ctx, database.ExamCheckPlacementParams{ModuleID: moduleID, Version: version})
	return err
}

func (a Assignment) Key() string { return a.ModuleID + "|" + a.Version }

func Scope(assignments []Assignment) ExamFilter {
	var scope ExamFilter
	add := func(values []string, value string) []string {
		if !slices.Contains(values, value) {
			return append(values, value)
		}
		return values
	}
	for _, a := range assignments {
		scope.Programs = add(scope.Programs, a.ProgramID)
		scope.Degrees = add(scope.Degrees, DegreeValue(a.Degree))
		scope.Versions = add(scope.Versions, a.Version)
	}
	slices.Sort(scope.Programs)
	slices.Sort(scope.Degrees)
	slices.Sort(scope.Versions)
	return scope
}

func (r Submission) Scope() ExamFilter {
	var values []Assignment
	for _, document := range r.Documents {
		values = append(values, document.Assignments...)
	}
	return Scope(values)
}

func (c Catalog) Assignments(scope ExamFilter) []Assignment {
	scope = c.NormalizeFilter(scope)
	var result []Assignment
	for _, module := range c.Modules() {
		program, degree := module.Qualification()
		if !c.matchesLegacyProgram(scope, module.ProgramID, degree) {
			continue
		}
		if !slices.Contains(scope.Programs, "all") && !slices.Contains(scope.Programs, module.ProgramID) || !slices.Contains(scope.Degrees, DegreeValue(degree)) {
			continue
		}
		versions := module.versions
		if c.qualifications == nil {
			versions = c.ProgramVersions(module.ProgramID)
		}
		for _, version := range versions {
			if slices.Contains(scope.Versions, version) {
				result = append(result, Assignment{ModuleID: module.ID, ProgramID: module.ProgramID, Version: version, Title: module.Title, Program: program, Degree: degree})
			}
		}
	}
	return result
}

func ResolveModules(available []Assignment, titles []string) ([]Assignment, ValidationErrors) {
	fields := ValidationErrors{}
	for _, title := range titles {
		if !slices.ContainsFunc(available, func(a Assignment) bool { return a.Title == title }) {
			fields["module_id"] = "Wähle gültige Module aus."
		}
	}
	var result []Assignment
	for _, a := range available {
		if slices.Contains(titles, a.Title) {
			result = append(result, a)
		}
	}
	return result, fields
}

func (s SubmissionDraft) placements() []Assignment {
	if len(s.Assignments) > 0 {
		return s.Assignments
	}
	return []Assignment{{ModuleID: s.ModuleID, Version: s.Version}}
}

func assignments(ctx context.Context, db database.DBTX, entryID int64) ([]Assignment, error) {
	rows, err := database.New(db).ExamAssignments(ctx, entryID)
	if err != nil {
		return nil, err
	}
	var result []Assignment
	for _, row := range rows {
		a := Assignment{Title: row.Title, Version: row.Version, Program: row.Program, Degree: row.Degree}
		if a.Degree == "" {
			a.Program, a.Degree = ProgramName(a.Program)
		}
		a.ProgramID, err = studyProgramID(ctx, db, row.ProgramID)
		if err != nil {
			return nil, err
		}
		a.ModuleID, err = lookupID(ctx, db, "modules", row.ModuleID)
		if err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, nil
}

func canonicalEntry(ctx context.Context, db database.DBTX, entryID int64) (database.Archive, error) {
	queries := database.New(db)
	canonical, err := queries.ExamCanonicalEntryID(ctx, entryID)
	if err != nil {
		return database.Archive{}, err
	}
	return queries.GetArchiveEntry(ctx, canonical)
}

func writeAssignments(ctx context.Context, tx *sql.Tx, entryID int64, values []Assignment) error {
	queries := database.New(tx)
	if err := queries.ExamDeleteAssignments(ctx, entryID); err != nil {
		return err
	}
	for _, a := range values {
		module, err := resolveIntID(ctx, tx, "modules", a.ModuleID)
		if err != nil {
			return err
		}
		if err := queries.ExamAddAssignment(ctx, database.ExamAddAssignmentParams{EntryID: entryID, ModuleID: module, Version: a.Version}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Exams) Settings(ctx context.Context, userID int64) (ExamFilter, error) {
	if _, err := accountRole(ctx, s.db, userID); err != nil {
		return ExamFilter{}, err
	}
	queries := database.New(s.db)
	preferences, err := queries.ExamPreferences(ctx, userID)
	if err == nil {
		var f ExamFilter
		for _, field := range []struct {
			raw    string
			values *[]string
		}{{preferences.Programs, &f.Programs}, {preferences.Degrees, &f.Degrees}, {preferences.Versions, &f.Versions}} {
			if err := json.Unmarshal([]byte(field.raw), field.values); err != nil {
				return f, err
			}
		}
		return s.publicFilter(ctx, f)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ExamFilter{}, err
	}
	qualification, err := queries.ExamAccountQualification(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ExamFilter{}, nil
	}
	if err != nil {
		return ExamFilter{}, err
	}
	degree := qualification.Degree
	if degree == "" {
		_, degree = ProgramName(qualification.Program)
	}
	id, err := studyProgramID(ctx, s.db, qualification.ID)
	if err != nil {
		return ExamFilter{}, err
	}
	result := ExamFilter{Programs: []string{id}}
	if degree != "" {
		result.Degrees = []string{degree}
	}
	return s.publicFilter(ctx, result)
}

func (s *Exams) SaveSettings(ctx context.Context, userID int64, filter ExamFilter) error {
	if _, err := accountRole(ctx, s.db, userID); err != nil {
		return err
	}
	catalog, err := s.CatalogOptions(ctx)
	if err != nil {
		return err
	}
	filter = catalog.NormalizeFilter(filter)
	for _, group := range []struct{ values, known []string }{{filter.Programs, append(catalog.Programs(), "all")}, {filter.Degrees, catalog.Degrees()}, {filter.Versions, catalog.Versions()}} {
		if len(group.values) > 100 || slices.ContainsFunc(group.values, func(value string) bool { return !slices.Contains(group.known, value) }) {
			return ValidationErrors{"settings": "Wähle gültige Studiengänge, Abschlüsse und Prüfungsordnungen aus."}
		}
	}
	encode := func(values []string) string {
		unique := slices.Clone(values)
		slices.Sort(unique)
		unique = slices.Compact(unique)
		if unique == nil {
			unique = []string{}
		}
		value, _ := json.Marshal(unique)
		return string(value)
	}
	return database.New(s.db).ExamSavePreferences(ctx, database.ExamSavePreferencesParams{
		UserID: userID, Programs: encode(filter.Programs), Degrees: encode(filter.Degrees), Versions: encode(filter.Versions),
	})
}

func (s *Exams) publicFilter(ctx context.Context, f ExamFilter) (ExamFilter, error) {
	var c Catalog
	if err := c.loadPrograms(ctx, s.db); err != nil {
		return ExamFilter{}, err
	}
	return c.NormalizeFilter(f), nil
}
