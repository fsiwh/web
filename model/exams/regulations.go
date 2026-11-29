package exams

import (
	"context"
	"slices"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
)

const RegulationsPerPage = 20

type Regulation struct {
	ProgramID, Program, Degree, Version string
	Source                              *RegulationSource
}

type RegulationDirectory struct{ records []Regulation }
type RegulationFilter struct{ Query, Program, Degree, Version string }
type RegulationPage struct {
	Records      []Regulation
	Total, Pages int
}

func (s *Service) Regulations(ctx context.Context) (RegulationDirectory, error) {
	rows, err := database.New(s.db).ExamRegulations(ctx)
	if err != nil {
		return RegulationDirectory{}, err
	}
	sources, err := s.storedRegulationSources(ctx)
	if err != nil {
		return RegulationDirectory{}, err
	}
	var result RegulationDirectory
	for _, row := range rows {
		r := Regulation{Program: row.Program, Degree: row.Degree, Version: row.Version}
		if r.Degree == "" {
			r.Program, r.Degree = ProgramName(r.Program)
		}
		r.ProgramID, err = lookupID(ctx, s.db, "programs", row.ProgramID)
		if err != nil {
			return RegulationDirectory{}, err
		}
		for j := range sources {
			source := &sources[j]
			programMatches := source.Program == r.Program || source.Program == "Internet-Sicherheit" && r.Program == "Internetsicherheit"
			if programMatches && source.Degree == r.Degree && source.Version == r.Version {
				r.Source = source
				break
			}
		}
		result.records = append(result.records, r)
	}
	return result, nil
}

func (d RegulationDirectory) Get(program, version string) (Regulation, bool) {
	for _, record := range d.records {
		if record.ProgramID == program && record.Version == version {
			return record, true
		}
	}
	return Regulation{}, false
}

func (d RegulationDirectory) Programs() []string {
	var values []string
	for _, record := range d.records {
		values = appendUnique(values, record.Program)
	}
	slices.Sort(values)
	return values
}

func (d RegulationDirectory) Versions() []string {
	var values []string
	for _, record := range d.records {
		values = appendUnique(values, record.Version)
	}
	slices.Sort(values)
	slices.Reverse(values)
	return values
}

func (d RegulationDirectory) Filter(f RegulationFilter, number int) (RegulationPage, bool) {
	query := strings.ToLower(strings.TrimSpace(f.Query))
	var records []Regulation
	for _, record := range d.records {
		if !strings.Contains(strings.ToLower(record.Program+" "+record.Version), query) ||
			f.Program != "" && f.Program != record.Program || f.Degree != "" && f.Degree != DegreeValue(record.Degree) || f.Version != "" && f.Version != record.Version {
			continue
		}
		records = append(records, record)
	}
	page := RegulationPage{Total: len(records), Pages: max(1, (len(records)+RegulationsPerPage-1)/RegulationsPerPage)}
	if number < 1 || number > page.Pages {
		return page, false
	}
	start := (number - 1) * RegulationsPerPage
	page.Records = records[start:min(start+RegulationsPerPage, len(records))]
	return page, true
}
