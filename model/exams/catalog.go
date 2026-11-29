package exams

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/storage"
)

type Exam struct {
	Title, Program, Version, Date, Description string
	Pages                                      int
	Degree                                     string
	ModuleID                                   string
	ProgramID                                  string
	ID                                         string
	Bytes                                      int64
	OwnerID                                    int64
	Number                                     int
	Assignments                                []Assignment
	programs, degrees, versions                []string
}

func (e Exam) CanRevise(userID int64, role string) bool {
	return e.ID != "" && userID != 0 && (e.OwnerID == userID || role == "admin" || role == "editor")
}

type Filter struct {
	Query          string
	Programs       []string
	Versions       []string
	Degrees        []string
	legacyPrograms []string
}

type Module struct {
	ID, Title            string
	ProgramID            string
	Program              string
	Exams                []Exam
	StudyProgram, Degree string
	versions             []string
}

func (m Module) Qualification() (string, string) {
	if m.StudyProgram != "" && m.Degree != "" {
		return m.StudyProgram, m.Degree
	}
	return ProgramName(m.Program)
}

func (m Module) Programs() []string {
	var programs []string
	for _, exam := range m.Exams {
		if len(exam.Assignments) > 0 {
			for _, assignment := range exam.Assignments {
				if !slices.Contains(programs, assignment.Program) {
					programs = append(programs, assignment.Program)
				}
			}
			continue
		}
		if !slices.Contains(programs, exam.Program) {
			programs = append(programs, exam.Program)
		}
	}
	return programs
}

type Catalog struct {
	exams                       []Exam
	modules                     []Module
	programs, versions, degrees []string
	programVersions             map[string][]string
	programLabels               map[string]string
	qualifications              map[int64]qualification
}

func (c Catalog) ProgramLabel(id string) string {
	if label := c.programLabels[id]; label != "" {
		return label
	}
	return id
}

func (c Catalog) ProgramVersions(program string) []string {
	return slices.Clone(c.programVersions[program])
}

func mergeExam(target *Exam, value Exam) {
	for _, a := range value.Assignments {
		if !slices.ContainsFunc(target.Assignments, func(existing Assignment) bool {
			return existing.ModuleID == a.ModuleID && existing.Version == a.Version
		}) {
			target.Assignments = append(target.Assignments, a)
		}
	}
	if target.programs == nil {
		target.programs = []string{target.Program}
		target.degrees = []string{target.Degree}
		target.versions = []string{target.Version}
	}
	target.programs = appendUnique(target.programs, value.Program)
	target.degrees = appendUnique(target.degrees, value.Degree)
	target.versions = appendUnique(target.versions, value.Version)
	target.Program = strings.Join(target.programs, ", ")
	target.Degree = strings.Join(target.degrees, ", ")
	target.Version = strings.Join(target.versions, ", ")
}

func (c Catalog) Programs() []string { return slices.Clone(c.programs) }

func (c Catalog) Versions() []string { return slices.Clone(c.versions) }

func (c Catalog) Degrees() []string { return slices.Clone(c.degrees) }

func (c Catalog) FindModule(id string) (Module, bool) {
	known := c.modules
	if known == nil {
		known = c.ExamModules()
	}
	for _, module := range known {
		if module.ID != id {
			continue
		}
		for _, matching := range c.ExamModules() {
			if matching.ID == id || c.modules != nil && matching.Title == module.Title {
				return matching, true
			}
		}
		module.Exams = nil
		return module, true
	}
	return Module{}, false
}

func (c Catalog) ExamModules() []Module {
	modules := make([]Module, 0)
	indices := make(map[string]int)
	for _, exam := range c.exams {
		key := exam.ModuleID
		if c.modules != nil {
			key = exam.Title
		}
		index, exists := indices[key]
		if !exists {
			index = len(modules)
			indices[key] = index
			moduleID := exam.ModuleID
			if c.modules != nil {
				for _, m := range c.modules {
					if m.Title == exam.Title {
						moduleID = m.ID
						break
					}
				}
			}
			modules = append(modules, Module{ID: moduleID, Title: exam.Title})
		}
		found := false
		for i := range modules[index].Exams {
			if exam.ID != "" && modules[index].Exams[i].ID == exam.ID {
				mergeExam(&modules[index].Exams[i], exam)
				found = true
				break
			}
		}
		if found {
			continue
		}
		modules[index].Exams = append(modules[index].Exams, exam)
	}
	return modules
}

func (c Catalog) Documents() []Exam {
	var result []Exam
	indices := map[string]int{}
	for _, exam := range c.exams {
		if i, ok := indices[exam.ID]; exam.ID != "" && ok {
			mergeExam(&result[i], exam)
			continue
		}
		indices[exam.ID] = len(result)
		result = append(result, exam)
	}
	return result
}

var ErrNotFound = errors.New("Die Datei wurde nicht gefunden.")

var ErrStorage = errors.New("Der Dateispeicher ist nicht erreichbar.")

type Storage interface {
	GetObject(context.Context, string) (*storage.Object, error)
}

type Service struct {
	db      *sql.DB
	storage Storage
}

func NewService(db *sql.DB, storage Storage) *Service { return &Service{db: db, storage: storage} }

var degreeSuffixes = []struct{ value, degree string }{
	{" (B. Sc.)", "Bachelor"}, {" (M. Sc.)", "Master"},
	{" (B.Sc.)", "Bachelor"}, {" (M.Sc.)", "Master"},
}

func ProgramName(name string) (string, string) {
	for _, suffix := range degreeSuffixes {
		if base, ok := strings.CutSuffix(name, suffix.value); ok {
			return base, suffix.degree
		}
	}
	return name, ""
}

func appendUnique(values []string, value string) []string {
	if value != "" && !slices.Contains(values, value) {
		return append(values, value)
	}
	return values
}

func (s *Service) CatalogOptions(ctx context.Context) (Catalog, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, err
	}
	defer tx.Rollback()
	q := database.New(tx)
	result := Catalog{modules: []Module{}, programVersions: map[string][]string{}}
	if err := result.loadPrograms(ctx, tx); err != nil {
		return Catalog{}, err
	}
	versions, err := q.ListProgramVersions(ctx)
	if err != nil {
		return Catalog{}, err
	}
	qualificationVersions := map[int64][]string{}
	for _, v := range versions {
		result.versions = appendUnique(result.versions, v.Name)
		program := result.qualifications[v.ProgramID].program
		result.programVersions[program] = appendUnique(result.programVersions[program], v.Name)
		qualificationVersions[v.ProgramID] = appendUnique(qualificationVersions[v.ProgramID], v.Name)
	}
	if err := result.loadModules(ctx, tx, qualificationVersions); err != nil {
		return Catalog{}, err
	}
	publishedVersions, err := q.ListPublishedExamVersions(ctx)
	if err != nil {
		return Catalog{}, err
	}
	for _, version := range publishedVersions {
		result.versions = appendUnique(result.versions, version)
	}
	result.sortFilters()
	return result, tx.Commit()
}

func (c Catalog) sortFilters() {
	c.sortPrograms()
	slices.Sort(c.degrees)
	slices.Sort(c.versions)
	slices.Reverse(c.versions)
}

func (c Catalog) Modules() []Module { return slices.Clone(c.modules) }

func parseDate(value string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", time.RFC3339, "02.01.2006"} {
		if date, err := time.Parse(layout, value); err == nil {
			return date, nil
		}
	}
	return time.Time{}, errors.New("invalid exam date")
}

func (s *Service) Open(ctx context.Context, userID int64, value string) (*storage.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, storageOperationTimeout)
	defer cancel()
	return s.open(ctx, userID, value, true)
}

func (s *Service) open(ctx context.Context, userID int64, value string, retry bool) (*storage.Object, error) {
	role, err := accountRole(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	id, err := resolveID(ctx, s.db, "documents", value)
	if err != nil || id <= 0 {
		return nil, ErrNotFound
	}
	queries := database.New(s.db)
	download, err := queries.ExamDownload(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !canDownload(Status(download.Status), download.UserID, userID, role) {
		return nil, ErrNotFound
	}
	if s.storage == nil {
		return nil, ErrStorage
	}
	key, size := download.BlobKey, download.Nbytes
	verify := key != ""
	if key == "" {
		key = storage.ExamSourceKey(strconv.FormatInt(id, 10))
	}
	object, err := s.storage.GetObject(ctx, key)
	if err != nil {
		if retry && errors.Is(err, storage.ErrNotFound) {
			return s.open(ctx, userID, value, false)
		}
		return nil, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	if object.Info.Size != size {
		object.Close()
		return nil, fmt.Errorf("%w: stored size differs from exam record %d", ErrStorage, id)
	}
	contents, readErr := io.ReadAll(io.LimitReader(object, size+1))
	readErr = errors.Join(readErr, object.Close())
	if readErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrStorage, readErr)
	}
	if int64(len(contents)) != size || verify && fmt.Sprintf("%x", sha256.Sum256(contents)) != download.Checksum {
		return nil, fmt.Errorf("%w: stored checksum or size differs", ErrStorage)
	}
	role, err = accountRole(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	access, err := queries.ExamDownloadAccess(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !canDownload(Status(access.Status), access.UserID, userID, role) {
		return nil, ErrNotFound
	}
	return &storage.Object{ReadCloser: bufferedObject{Reader: bytes.NewReader(contents)}, Info: object.Info}, nil
}

type bufferedObject struct{ *bytes.Reader }

func (bufferedObject) Close() error { return nil }

func canDownload(status Status, ownerID, userID int64, role string) bool {
	return status == Approved || ownerID == userID || status != Draft && canReview(role)
}
