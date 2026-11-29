package exams

import (
	"context"
	"slices"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
)

const StudyProgramsPerPage = 20

type StudyProgram struct {
	Name    string
	Degrees []string
	Modules int
}

type StudyProgramDirectory struct{ programs []StudyProgram }

type StudyProgramPage struct {
	Programs     []StudyProgram
	Total, Pages int
}

func (s *Service) StudyPrograms(ctx context.Context) (StudyProgramDirectory, error) {
	rows, err := database.New(s.db).ExamStudyPrograms(ctx)
	if err != nil {
		return StudyProgramDirectory{}, err
	}
	result := StudyProgramDirectory{}
	indices := map[int64]int{}
	for _, row := range rows {
		index, exists := indices[row.ID]
		if !exists {
			index = len(result.programs)
			indices[row.ID] = index
			result.programs = append(result.programs, StudyProgram{Name: row.Name})
		}
		program := &result.programs[index]
		program.Degrees = appendUnique(program.Degrees, DegreeValue(row.Degree))
		program.Modules += int(row.ModuleCount)
	}
	return result, nil
}

func (d StudyProgramDirectory) Filter(query, degree string, number int) (StudyProgramPage, bool) {
	query = strings.ToLower(strings.TrimSpace(query))
	var records []StudyProgram
	for _, program := range d.programs {
		if strings.Contains(strings.ToLower(program.Name), query) && (degree == "" || slices.Contains(program.Degrees, degree)) {
			records = append(records, program)
		}
	}
	page := StudyProgramPage{Total: len(records), Pages: max(1, (len(records)+StudyProgramsPerPage-1)/StudyProgramsPerPage)}
	if number < 1 || number > page.Pages {
		return page, false
	}
	start := (number - 1) * StudyProgramsPerPage
	page.Programs = records[start:min(start+StudyProgramsPerPage, len(records))]
	return page, true
}
