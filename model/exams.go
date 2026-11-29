package model

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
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

type ExamFilter struct {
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

type Storage interface {
	GetObject(context.Context, string) (*storage.Object, error)
}

type Exams struct {
	db      *sql.DB
	storage Storage
}

func NewExams(db *sql.DB, storage Storage) *Exams { return &Exams{db: db, storage: storage} }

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

func (s *Exams) CatalogOptions(ctx context.Context) (Catalog, error) {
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

func parseExamDate(value string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", time.RFC3339, "02.01.2006"} {
		if date, err := time.Parse(layout, value); err == nil {
			return date, nil
		}
	}
	return time.Time{}, errors.New("invalid exam date")
}

func (s *Exams) Open(ctx context.Context, userID int64, value string) (*storage.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, storageOperationTimeout)
	defer cancel()
	return s.open(ctx, userID, value, true)
}

func (s *Exams) open(ctx context.Context, userID int64, value string, retry bool) (*storage.Object, error) {
	role, err := accountRole(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	id, err := resolveIntID(ctx, s.db, "documents", value)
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

type Status string

const (
	Draft    Status = "draft"
	Pending  Status = "pending"
	Approved Status = "approved"
	Rejected Status = "rejected"
)

type Submission struct {
	ID, Name, Title, Program, ModuleID, Version, Date, Comment, RevisionOf string
	UserID                                                                 int64
	UserPublicID                                                           string
	Status                                                                 Status
	CreatedAt                                                              string
	SubmittedAt, ReviewedAt                                                *string
	Documents                                                              []Exam
	Count                                                                  int
	ModuleCount                                                            int
	Assignments                                                            []Assignment
	SharedAssignments                                                      bool
	EditToken                                                              string
}

func accountRole(ctx context.Context, db database.DBTX, userID int64) (string, error) {
	role, err := database.New(db).ExamAccountRole(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrForbidden
	}
	return role, err
}

func canReview(role string) bool { return role == "admin" || role == "editor" }

func requireReviewer(ctx context.Context, db database.DBTX, userID int64) error {
	role, err := accountRole(ctx, db, userID)
	if err == nil && !canReview(role) {
		return ErrForbidden
	}
	return err
}

func lockForReview(ctx context.Context, tx *sql.Tx, userID int64, submissionID string) error {
	if err := database.New(tx).ExamLockSubmission(ctx, submissionID); err != nil {
		return err
	}
	return requireReviewer(ctx, tx, userID)
}

func (s *Exams) Submission(ctx context.Context, userID int64, value string, reviewer bool) (Submission, error) {
	value, err := resolveSubmission(ctx, s.db, value)
	if err != nil {
		return Submission{}, err
	}
	role, err := accountRole(ctx, s.db, userID)
	if err != nil {
		return Submission{}, err
	}
	if reviewer && !canReview(role) {
		return Submission{}, ErrForbidden
	}
	queries := database.New(s.db)
	header, err := queries.ExamSubmissionHeader(ctx, value)
	if errors.Is(err, sql.ErrNoRows) {
		return Submission{}, ErrNotFound
	}
	if err != nil {
		return Submission{}, err
	}
	result := Submission{ID: header.ID, UserID: header.UserID, Status: Status(header.Status), CreatedAt: header.CreatedAt, SubmittedAt: header.SubmittedAt, ReviewedAt: header.ReviewedAt, Name: header.Name}
	if (reviewer && result.Status == Draft) || (!reviewer && result.UserID != userID) {
		return Submission{}, ErrNotFound
	}
	if header.RevisionOf != nil {
		result.RevisionOf = strconv.FormatInt(*header.RevisionOf, 10)
	}
	rows, err := queries.ExamSubmissionDocuments(ctx, &value)
	if err != nil {
		return Submission{}, err
	}
	if len(rows) == 0 {
		return Submission{}, ErrNotFound
	}
	result.Count = len(rows)
	result.SharedAssignments = true
	for i, row := range rows {
		result.ModuleID = strconv.FormatInt(row.ModuleID, 10)
		result.Program, result.Version, result.Date, result.Comment = row.Program, row.Version, row.ExamDate, row.Comment
		result.Documents = append(result.Documents, Exam{ID: strconv.FormatInt(row.ID, 10), ModuleID: result.ModuleID, Title: row.Title, Date: row.ExamDate, Bytes: row.Nbytes, Number: i + 1})
		selected, err := assignments(ctx, s.db, row.ID)
		if err != nil {
			return Submission{}, err
		}
		result.Documents[i].Assignments = selected
		if i == 0 {
			result.Assignments = selected
			continue
		}
		if !slices.EqualFunc(result.Assignments, selected, func(a, b Assignment) bool { return a.ModuleID == b.ModuleID && a.Version == b.Version }) {
			result.SharedAssignments = false
		}
	}
	var titles []string
	for _, a := range result.Assignments {
		if !slices.Contains(titles, a.Title) {
			titles = append(titles, a.Title)
		}
	}
	result.Title = strings.Join(titles, ", ")
	if reviewer {
		result.EditToken, err = submissionEditToken(ctx, s.db, value)
		if err != nil {
			return Submission{}, err
		}
	}
	result.ID, err = publicid.Lookup(ctx, s.db, "submissions", result.ID)
	if err != nil {
		return Submission{}, err
	}
	result.UserPublicID, err = publicid.Lookup(ctx, s.db, "users", strconv.FormatInt(result.UserID, 10))
	if err != nil {
		return Submission{}, err
	}
	if result.RevisionOf != "" {
		result.RevisionOf, err = publicid.Lookup(ctx, s.db, "documents", result.RevisionOf)
		if err != nil {
			return Submission{}, err
		}
	}
	result.ModuleID, err = publicid.Lookup(ctx, s.db, "modules", result.ModuleID)
	if err != nil {
		return Submission{}, err
	}
	for i := range result.Documents {
		d := &result.Documents[i]
		d.ID, err = publicid.Lookup(ctx, s.db, "documents", d.ID)
		if err != nil {
			return Submission{}, err
		}
		d.ModuleID, err = publicid.Lookup(ctx, s.db, "modules", d.ModuleID)
		if err != nil {
			return Submission{}, err
		}
	}
	return result, nil
}

func (s *Exams) Submissions(ctx context.Context, userID int64, reviewer bool) ([]Submission, error) {
	role, err := accountRole(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	if reviewer && !canReview(role) {
		return nil, ErrForbidden
	}
	params := database.ExamSubmissionsParams{UserID: userID}
	if reviewer {
		params.Reviewer = 1
	}
	rows, err := database.New(s.db).ExamSubmissions(ctx, params)
	if err != nil {
		return nil, err
	}
	var result []Submission
	for _, row := range rows {
		current := Submission{ID: row.ID, UserID: row.UserID, Status: Status(row.Status), CreatedAt: row.CreatedAt, SubmittedAt: row.SubmittedAt, Name: row.Name, Title: row.Title, Count: int(row.DocumentCount), ModuleCount: int(row.ModuleCount)}
		current.ID, err = publicid.Lookup(ctx, s.db, "submissions", current.ID)
		if err != nil {
			return nil, err
		}
		current.UserPublicID, err = lookupID(ctx, s.db, "users", current.UserID)
		if err != nil {
			return nil, err
		}
		result = append(result, current)
	}
	return result, nil
}

func (s *Exams) Submit(ctx context.Context, userID int64, value string) error {
	publicSubmissionID := value
	value, err := resolveSubmission(ctx, s.db, value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := accountRole(ctx, tx, userID); err != nil {
		return err
	}
	queries := database.New(tx)
	status, err := queries.ExamOwnedSubmissionStatus(ctx, database.ExamOwnedSubmissionStatusParams{ID: value, UserID: userID})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if Status(status) == Pending {
		return nil
	}
	if Status(status) != Draft {
		return ErrConflict
	}
	if err := queries.ExamMarkPending(ctx, value); err != nil {
		return err
	}
	if err := queries.ExamQueueReviewerMail(ctx, value); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Audit(ctx, "submission.submitted", "success", userID, slog.String("submission_id", publicSubmissionID))
	return nil
}

func (s *Exams) Review(ctx context.Context, userID int64, value string, approve bool) error {
	return s.review(ctx, userID, value, approve, nil)
}

func (s *Exams) ReviewVersion(ctx context.Context, userID int64, value string, approve bool, expectedToken string) error {
	return s.review(ctx, userID, value, approve, &expectedToken)
}

func (s *Exams) review(ctx context.Context, userID int64, value string, approve bool, expectedToken *string) error {
	publicSubmissionID := value
	value, err := resolveSubmission(ctx, s.db, value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockForReview(ctx, tx, userID, value); err != nil {
		return err
	}
	queries := database.New(tx)
	state, err := queries.ExamReviewState(ctx, value)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if expectedToken != nil {
		if err := checkEditToken(ctx, tx, value, *expectedToken); err != nil {
			return err
		}
	}
	status, base := Status(state.Status), state.RevisionOf
	target := Rejected
	if approve {
		target = Approved
	}
	if status == target {
		return nil
	}
	if status != Pending && status != Approved && status != Rejected {
		return ErrConflict
	}
	ids, err := queries.ExamSubmissionEntries(ctx, &value)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrNotFound
	}
	if approve {
		for _, id := range ids {
			entry, err := queries.GetArchiveEntry(ctx, id)
			if err != nil {
				return err
			}
			newerHead, err := queries.ExamHasNewerHead(ctx, database.ExamHasNewerHeadParams{GroupID: entry.GroupID, EditVersion: entry.EditVersion})
			if err != nil {
				return err
			}
			if newerHead != 0 {
				return ErrConflict
			}
			if base == nil && entry.GroupID == entry.ID {
				existing, err := queries.ExamMatchingDocument(ctx, database.ExamMatchingDocumentParams{
					ID: entry.ID, OwnerID: entry.UserID, Checksum: entry.Checksum, Nbytes: entry.Nbytes, ExamDate: entry.ExamDate, Comment: entry.Comment,
				})
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if err == nil {
					if err := queries.ExamCopyAssignments(ctx, database.ExamCopyAssignmentsParams{EntryID: id, SourceID: existing.ID}); err != nil {
						return err
					}
					if err := queries.ExamAliasGroup(ctx, database.ExamAliasGroupParams{GroupID: entry.GroupID, CanonicalGroupID: existing.GroupID}); err != nil {
						return err
					}
					if err := queries.ExamMoveEntryToGroup(ctx, database.ExamMoveEntryToGroupParams{GroupID: existing.GroupID, EditVersion: existing.NextVersion, ID: id}); err != nil {
						return err
					}
					entry.GroupID = existing.GroupID
				}
			}
			if base != nil {
				latest, err := queries.GetLatestByGroupId(ctx, entry.GroupID)
				if errors.Is(err, sql.ErrNoRows) || err == nil && latest.ID != *base {
					return ErrConflict
				}
				if err != nil {
					return err
				}
			}
			_, err = queries.ExamModuleTitle(ctx, entry.ModuleID)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			selected, err := assignments(ctx, tx, id)
			if err != nil {
				return err
			}
			if len(selected) == 0 {
				return ErrConflict
			}
			for _, a := range selected {
				moduleID, err := resolveIntID(ctx, tx, "modules", a.ModuleID)
				if err != nil {
					return err
				}
				err = checkPlacement(ctx, tx, moduleID, a.Version)
				if errors.Is(err, sql.ErrNoRows) {
					return ErrConflict
				}
				if err != nil {
					return err
				}
			}
			if err := queries.ClearLatestFlagByGroupId(ctx, entry.GroupID); err != nil {
				return err
			}
			if err := queries.ExamClearAliasHeads(ctx, entry.GroupID); err != nil {
				return err
			}
			if err := queries.ExamSetEntryLatest(ctx, database.ExamSetEntryLatestParams{ID: id, IsLatest: 1}); err != nil {
				return err
			}
		}
	} else if status == Approved {
		for _, id := range ids {
			entry, err := queries.GetArchiveEntry(ctx, id)
			if err != nil {
				return err
			}
			if entry.IsLatest == 0 {
				continue
			}
			if err := queries.ExamSetEntryLatest(ctx, database.ExamSetEntryLatestParams{ID: id, IsLatest: 0}); err != nil {
				return err
			}
			if err := queries.ExamRestorePriorHead(ctx, database.ExamRestorePriorHeadParams{GroupID: entry.GroupID, EditVersion: entry.EditVersion, SubmissionID: value}); err != nil {
				return err
			}
		}
	}
	if err := queries.ExamSetDecision(ctx, database.ExamSetDecisionParams{Status: string(target), UserID: &userID, ID: value}); err != nil {
		return err
	}
	if err := queries.ExamQueueDecisionMail(ctx, database.ExamQueueDecisionMailParams{SubmissionID: value, Status: string(target)}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Audit(ctx, "submission.reviewed", "success", userID, slog.String("submission_id", publicSubmissionID), slog.String("previous_status", string(status)), slog.String("status", string(target)))
	return nil
}

func submissionEditToken(ctx context.Context, db database.DBTX, submissionID string) (string, error) {
	rows, err := database.New(db).ExamEditTokenRows(ctx, submissionID)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", ErrNotFound
	}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for _, row := range rows {
		values := []string{row.Status, row.RevisionOf, row.ReviewedAt, row.ReviewedBy,
			strconv.FormatInt(row.ID, 10), strconv.FormatInt(row.GroupID, 10), strconv.FormatInt(row.EditVersion, 10),
			strconv.FormatInt(row.IsLatest, 10), strconv.FormatInt(row.ModuleID, 10), row.Version, row.ExamDate,
			row.Comment, row.Checksum, strconv.FormatInt(row.Nbytes, 10), row.UpdatedAt,
			strconv.FormatInt(row.PlacementModuleID, 10), row.PlacementVersion}
		if err := encoder.Encode(values); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func checkEditToken(ctx context.Context, db database.DBTX, submissionID, expected string) error {
	current, err := submissionEditToken(ctx, db, submissionID)
	if err == nil && (expected == "" || current != expected) {
		return ErrConflict
	}
	return err
}

func (s *Exams) EditSubmission(ctx context.Context, userID int64, submission SubmissionDraft, expected string) (result UploadResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, storageOperationTimeout)
	defer cancel()
	if err := requireReviewer(ctx, s.db, userID); err != nil {
		return result, err
	}
	if submission.SubmissionID == "" {
		return result, ErrNotFound
	}
	submission.RevisionOf = ""
	if fields := submission.Validate(); len(fields) > 0 {
		return result, fields
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	publicSubmissionID := submission.SubmissionID
	submission.SubmissionID, err = resolveSubmission(ctx, tx, submission.SubmissionID)
	if err != nil {
		return result, err
	}
	if err := lockForReview(ctx, tx, userID, submission.SubmissionID); err != nil {
		return result, err
	}
	queries := database.New(tx)
	status, err := queries.ExamSubmissionStatus(ctx, submission.SubmissionID)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, err
	}
	if Status(status) != Pending && Status(status) != Approved && Status(status) != Rejected {
		return result, ErrConflict
	}
	if err := checkEditToken(ctx, tx, submission.SubmissionID, expected); err != nil {
		return result, err
	}
	if _, err := prepare(ctx, tx, userID, submission); err != nil {
		return result, err
	}
	entries, err := queries.ExamEditableEntries(ctx, &submission.SubmissionID)
	if err != nil {
		return result, err
	}
	if len(entries) != 1 || Status(status) == Approved && entries[0].IsLatest == 0 {
		return result, ErrConflict
	}
	entryID := entries[0].ID
	if err := tx.Rollback(); err != nil {
		return result, err
	}
	storage, ok := s.storage.(writableStorage)
	if !ok {
		return result, ErrStorage
	}
	var attempts []string
	committed := false
	defer func() {
		if !committed {
			err = s.discardStaged(ctx, storage, attempts, err)
		}
	}()
	var object stagedObject
	if len(submission.Documents) > 0 {
		object, err = stageObject(ctx, s.db, storage, submission.Documents[0], &attempts)
		if err != nil {
			return result, err
		}
	}
	tx, err = s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	queries = database.New(tx)
	if err := lockForReview(ctx, tx, userID, submission.SubmissionID); err != nil {
		return result, err
	}
	if err := checkEditToken(ctx, tx, submission.SubmissionID, expected); err != nil {
		return result, err
	}
	metadata, err := prepare(ctx, tx, userID, submission)
	if err != nil {
		return result, err
	}
	placements := submission.placements()
	if len(submission.Documents) > 0 {
		checksum, err := object.attach(ctx, tx)
		if err != nil {
			return result, err
		}
		if err := queries.ExamReplaceEntryPDF(ctx, database.ExamReplaceEntryPDFParams{Checksum: checksum, Nbytes: object.size, ID: entryID}); err != nil {
			return result, err
		}
	}
	if err := queries.ExamUpdateEntry(ctx, database.ExamUpdateEntryParams{
		ModuleID: metadata.moduleID, Version: placements[0].Version, ExamDate: submission.Date, Comment: submission.comment(), ID: entryID,
	}); err != nil {
		return result, err
	}
	if err := writeAssignments(ctx, tx, entryID, placements); err != nil {
		return result, err
	}
	if err := retireObjects(ctx, tx); err != nil {
		return result, err
	}
	documentID, err := lookupID(ctx, tx, "documents", entryID)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	committed = true
	audit.Audit(ctx, "submission.edited", "success", userID, slog.String("submission_id", publicSubmissionID))
	s.cleanupReplaced(ctx, "exam")
	return UploadResult{SubmissionID: publicSubmissionID, ModuleID: placements[0].ModuleID, IDs: []string{documentID}}, nil
}

const MaxUploadBytes = 32 << 20

type SubmissionDraft struct {
	ModuleID, Version, Date, Comment, RevisionOf string
	SubmissionID                                 string `json:"RequestID"`
	Documents                                    [][]byte
	Assignments                                  []Assignment
}

type ValidationErrors map[string]string

func (e ValidationErrors) Error() string { return "Prüfe die Angaben im Formular." }

func (s SubmissionDraft) Validate() ValidationErrors {
	result := ValidationErrors{}
	if len(s.Assignments) > 1024 {
		result["module_id"] = "Wähle höchstens 1024 Zuordnungen aus."
	}
	if len(s.Assignments) == 0 && s.ModuleID == "" {
		result["module_id"] = "Wähle ein Modul aus."
	}
	if len(s.Assignments) == 0 && s.Version == "" {
		result["version"] = "Wähle eine Prüfungsordnung aus."
	}
	date, err := time.Parse("2006-01-02", s.Date)
	if err != nil || date.Year() < 1900 || date.Year() > 2100 {
		result["date"] = "Gib ein gültiges Prüfungsdatum zwischen 1900 und 2100 ein."
	}
	if len(s.Documents) == 0 && s.SubmissionID == "" {
		result["files"] = "Wähle eine Datei aus."
	}
	total := 0
	for _, document := range s.Documents {
		if message := PDFError(document); message != "" {
			result["files"] = message
			break
		}
		total += len(document)
	}
	if total > MaxUploadBytes || len(s.Documents) > 1 {
		result["files"] = "Wähle genau eine Datei aus."
	}
	if s.RevisionOf != "" && len(s.Documents) != 1 && !(s.SubmissionID != "" && len(s.Documents) == 0) {
		result["files"] = "Wähle genau eine Datei für die neue Revision aus."
	}
	return result
}

type writableStorage interface {
	Storage
	Upload(context.Context, string, io.Reader, int64, string) error
	Delete(context.Context, string) error
}

type UploadResult struct {
	ModuleID     string
	SubmissionID string `json:"RequestID"`
	IDs          []string
}

type prepared struct {
	moduleID, groupID, editVersion int64
	baseID                         int64
}

func prepare(ctx context.Context, db database.DBTX, userID int64, submission SubmissionDraft) (prepared, error) {
	role, err := accountRole(ctx, db, userID)
	if err != nil {
		return prepared{}, err
	}
	result := prepared{editVersion: 1}
	for i, a := range submission.placements() {
		moduleID, err := resolveIntID(ctx, db, "modules", a.ModuleID)
		if err != nil {
			return prepared{}, ValidationErrors{"module_id": "Wähle ein gültiges Modul aus."}
		}
		err = checkPlacement(ctx, db, moduleID, a.Version)
		if errors.Is(err, sql.ErrNoRows) {
			return prepared{}, ValidationErrors{"module_id": "Wähle gültige Module und dazugehörige Prüfungsordnungen aus."}
		}
		if err != nil {
			return prepared{}, err
		}
		if i == 0 {
			result.moduleID = moduleID
		}
	}
	if submission.RevisionOf == "" {
		return result, nil
	}
	parentID, err := resolveIntID(ctx, db, "documents", submission.RevisionOf)
	if err != nil {
		return prepared{}, ErrNotFound
	}
	parent, err := canonicalEntry(ctx, db, parentID)
	if errors.Is(err, sql.ErrNoRows) {
		return prepared{}, ErrNotFound
	}
	if err != nil {
		return prepared{}, err
	}
	queries := database.New(db)
	status, err := queries.ExamParentStatus(ctx, parent.ID)
	if err != nil {
		return prepared{}, err
	}
	if status != "approved" {
		return prepared{}, ErrNotFound
	}
	ownerID, err := queries.ExamOriginalOwner(ctx, parent.GroupID)
	if err != nil {
		return prepared{}, err
	}
	if !canReview(role) && userID != ownerID {
		return prepared{}, ErrForbidden
	}
	latestVersion, err := queries.ExamMaxEditVersion(ctx, parent.GroupID)
	if err != nil {
		return prepared{}, err
	}
	result.groupID, result.editVersion = parent.GroupID, latestVersion+1
	latest, err := queries.GetLatestByGroupId(ctx, parent.GroupID)
	if err != nil {
		return prepared{}, err
	}
	result.baseID = latest.ID
	return result, nil
}

func (s SubmissionDraft) comment() *string {
	if value := strings.TrimSpace(s.Comment); value != "" {
		return &value
	}
	return nil
}

func (s *Exams) SaveDraft(ctx context.Context, userID int64, submission SubmissionDraft) (result UploadResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, storageOperationTimeout)
	defer cancel()
	if fields := submission.Validate(); len(fields) != 0 {
		return result, fields
	}
	if _, err := prepare(ctx, s.db, userID, submission); err != nil {
		return result, err
	}
	if submission.SubmissionID != "" {
		current, err := s.Submission(ctx, userID, submission.SubmissionID, false)
		if err != nil {
			return result, err
		}
		if current.Status != Draft {
			return result, ErrConflict
		}
		if current.RevisionOf != submission.RevisionOf {
			return result, ErrConflict
		}
	}
	storage, ok := s.storage.(writableStorage)
	if !ok {
		return result, ErrStorage
	}
	var attempts []string
	committed := false
	defer func() {
		if !committed {
			err = s.discardStaged(ctx, storage, attempts, err)
		}
	}()
	var object stagedObject
	if len(submission.Documents) > 0 {
		object, err = stageObject(ctx, s.db, storage, submission.Documents[0], &attempts)
		if err != nil {
			return result, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	queries := database.New(tx)
	if submission.SubmissionID != "" {
		submission.SubmissionID, err = resolveSubmission(ctx, tx, submission.SubmissionID)
		if err != nil {
			return result, err
		}
	}
	if err := queries.ExamLockSubmission(ctx, submission.SubmissionID); err != nil {
		return result, err
	}
	metadata, err := prepare(ctx, tx, userID, submission)
	if err != nil {
		return result, err
	}
	submissionID := submission.SubmissionID
	if submissionID == "" {
		submissionID = publicid.New()
		var base *int64
		if metadata.baseID != 0 {
			base = &metadata.baseID
		}
		if err := queries.ExamInsertSubmission(ctx, database.ExamInsertSubmissionParams{ID: submissionID, UserID: userID, RevisionOf: base}); err != nil {
			return result, err
		}
	} else {
		owner, err := queries.ExamSubmissionOwner(ctx, submissionID)
		if err != nil {
			return result, err
		}
		if owner.UserID != userID || Status(owner.Status) != Draft {
			return result, ErrConflict
		}
		if len(submission.Documents) != 0 {
			if err := queries.ExamDeleteDraftDocuments(ctx, &submissionID); err != nil {
				return result, err
			}
		}
	}
	comment := submission.comment()
	placements := submission.placements()
	if len(submission.Documents) == 0 {
		if err := queries.ExamUpdateDraftDocuments(ctx, database.ExamUpdateDraftDocumentsParams{
			ModuleID: metadata.moduleID, Version: placements[0].Version, ExamDate: submission.Date, Comment: comment, SubmissionID: &submissionID,
		}); err != nil {
			return result, err
		}
	} else {
		checksum, err := object.attach(ctx, tx)
		if err != nil {
			return result, err
		}
		entryID, err := publicid.NextInteger(ctx, tx, "documents")
		if err != nil {
			return result, err
		}
		groupID := metadata.groupID
		if groupID == 0 {
			groupID = entryID
		}
		err = queries.ExamInsertDraftDocument(ctx, database.ExamInsertDraftDocumentParams{
			ID: entryID, GroupID: groupID, UserID: userID, ModuleID: metadata.moduleID, Version: placements[0].Version, ExamDate: submission.Date,
			Comment: comment, EditVersion: metadata.editVersion, AccessKey: rand.Text(), Nbytes: object.size, Checksum: checksum, SubmissionID: &submissionID,
		})
		if err != nil {
			return result, err
		}
		id, err := publicid.Ensure(ctx, tx, "documents", strconv.FormatInt(entryID, 10))
		if err != nil {
			return result, err
		}
		result.IDs = append(result.IDs, id)
	}
	entries, err := queries.ExamSubmissionEntries(ctx, &submissionID)
	if err != nil {
		return result, err
	}
	for _, entryID := range entries {
		if err := writeAssignments(ctx, tx, entryID, placements); err != nil {
			return result, err
		}
	}
	if err := retireObjects(ctx, tx); err != nil {
		return result, err
	}
	publicSubmissionID, err := publicid.Ensure(ctx, tx, "submissions", submissionID)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return UploadResult{}, err
	}
	committed = true
	result.ModuleID = placements[0].ModuleID
	result.SubmissionID = publicSubmissionID
	audit.Audit(ctx, "submission.draft_saved", "success", userID, slog.String("submission_id", publicSubmissionID), slog.Int("documents", len(entries)))
	s.cleanupReplaced(ctx, "draft")
	return result, nil
}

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

const storageOperationTimeout = 30 * time.Second

type stagedObject struct {
	checksum, key string
	size          int64
	existing      bool
}

func (s *Exams) discardStaged(ctx context.Context, storage writableStorage, attempts []string, err error) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, key := range attempts {
		if cleanupErr := storage.Delete(cleanup, key); cleanupErr != nil {
			queueErr := database.New(s.db).ExamQueueObjectCleanup(cleanup, key)
			err = errors.Join(errors.Join(err, fmt.Errorf("remove uncommitted object: %w", cleanupErr)), queueErr)
		}
	}
	return err
}

func retireObjects(ctx context.Context, tx *sql.Tx) error {
	queries := database.New(tx)
	if err := queries.ExamQueueRetiredObjects(ctx); err != nil {
		return err
	}
	if err := queries.ExamQueueRetiredLegacyObjects(ctx); err != nil {
		return err
	}
	return queries.ExamRemoveRetiredObjects(ctx)
}

func (s *Exams) cleanupReplaced(ctx context.Context, label string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.CleanupBlobs(cleanup); err != nil {
		log.Printf("Remove replaced %s object: %v", label, err)
	}
}

func stageObject(ctx context.Context, db database.DBTX, storage writableStorage, value []byte, attempts *[]string) (stagedObject, error) {
	digest := sha256.Sum256(value)
	checksum := hex.EncodeToString(digest[:])
	stored, err := database.New(db).ExamObject(ctx, checksum)
	if err == nil {
		object, err := storage.GetObject(ctx, stored.BlobKey)
		if err != nil {
			return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, err)
		}
		hash := sha256.New()
		n, readErr := io.Copy(hash, io.LimitReader(object, MaxPDFBytes+1))
		readErr = errors.Join(readErr, object.Close())
		if readErr != nil {
			return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, readErr)
		}
		if n != int64(len(value)) || stored.Nbytes != n || hex.EncodeToString(hash.Sum(nil)) != checksum {
			return stagedObject{}, fmt.Errorf("%w: Prüfsumme der vorhandenen Datei stimmt nicht überein", ErrStorage)
		}
		return stagedObject{checksum: checksum, key: stored.BlobKey, size: stored.Nbytes, existing: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return stagedObject{}, err
	}
	key := "archive/objects/" + checksum + "/" + rand.Text() + ".pdf"
	*attempts = append(*attempts, key)
	if err := storage.Upload(ctx, key, bytes.NewReader(value), int64(len(value)), "application/pdf"); err != nil {
		return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	return stagedObject{checksum: checksum, key: key, size: int64(len(value))}, nil
}

func (o stagedObject) attach(ctx context.Context, tx *sql.Tx) (string, error) {
	queries := database.New(tx)
	if o.existing {
		stored, err := queries.ExamObject(ctx, o.checksum)
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrConflict
		}
		if err != nil {
			return "", err
		}
		if stored.BlobKey != o.key || stored.Nbytes != o.size {
			return "", ErrConflict
		}
	} else {
		n, err := queries.ExamAttachObject(ctx, database.ExamAttachObjectParams{Checksum: o.checksum, BlobKey: o.key, Nbytes: o.size})
		if err != nil {
			return "", err
		}
		if n != 1 {
			return "", ErrConflict
		}
	}
	return o.checksum, nil
}

func (s *Exams) CleanupBlobs(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, storageOperationTimeout)
	defer cancel()
	storage, ok := s.storage.(writableStorage)
	if !ok {
		return nil
	}
	queries := database.New(s.db)
	keys, err := queries.ExamObjectCleanupBatch(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, key := range keys {
		if err := storage.Delete(ctx, key); err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if err := queries.ExamRemoveObjectCleanup(ctx, key); err != nil {
			return err
		}
	}
	return failures
}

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

type qualification struct {
	program, legacy, degree string
}

func (c *Catalog) loadPrograms(ctx context.Context, db database.DBTX) error {
	records, err := database.New(db).ExamQualifications(ctx)
	if err != nil {
		return err
	}
	c.qualifications = make(map[int64]qualification)
	c.programLabels = make(map[string]string)
	for _, record := range records {
		legacy, err := lookupID(ctx, db, "programs", record.ID)
		if err != nil {
			return err
		}
		program := legacy
		if record.StudyProgramID != nil {
			program, err = lookupID(ctx, db, "study_programs", *record.StudyProgramID)
			if err != nil {
				return err
			}
		}
		degree := record.Degree
		if degree == "" {
			_, degree = ProgramName(record.Name)
		}
		c.qualifications[record.ID] = qualification{program: program, legacy: legacy, degree: DegreeValue(degree)}
		c.programLabels[program] = record.Label
	}
	return nil
}

func (c Catalog) NormalizeFilter(f ExamFilter) ExamFilter {
	var programs, inferred []string
	infer := len(f.Programs) > 0
	for _, value := range f.Programs {
		matched := false
		for _, q := range c.qualifications {
			if value == q.legacy && q.legacy != q.program {
				if f.legacyPrograms == nil {
					f.legacyPrograms = slices.Clone(f.Programs)
				}
				programs = appendUnique(programs, q.program)
				inferred = appendUnique(inferred, q.degree)
				infer = infer && q.degree != ""
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		name, degree := ProgramName(value)
		for id, label := range c.programLabels {
			base, _ := ProgramName(label)
			if value == label || name == base {
				programs = appendUnique(programs, id)
				matched = true
			}
		}
		if !matched {
			programs = appendUnique(programs, value)
		}
		infer = infer && matched && degree != ""
		inferred = appendUnique(inferred, DegreeValue(degree))
	}
	f.Programs = programs
	if len(f.Degrees) == 0 && infer {
		f.Degrees = inferred
	}
	f.Degrees = slices.Clone(f.Degrees)
	for i := range f.Degrees {
		f.Degrees[i] = DegreeValue(f.Degrees[i])
	}
	return f
}

func (c Catalog) sortPrograms() {
	slices.SortFunc(c.programs, func(a, b string) int {
		if order := strings.Compare(strings.ToLower(c.ProgramLabel(a)), strings.ToLower(c.ProgramLabel(b))); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
}

func studyProgramID(ctx context.Context, db database.DBTX, legacy int64) (string, error) {
	id, err := database.New(db).ExamStudyProgramID(ctx, legacy)
	if errors.Is(err, sql.ErrNoRows) {
		return lookupID(ctx, db, "programs", legacy)
	}
	if err != nil {
		return "", err
	}
	return lookupID(ctx, db, "study_programs", id)
}

func (c Catalog) legacyPrograms(f ExamFilter) []string {
	var ids []string
	for id, q := range c.qualifications {
		if slices.Contains(f.Programs, q.program) && c.matchesLegacyProgram(f, q.program, q.degree) {
			ids = append(ids, strconv.FormatInt(id, 10))
		}
	}
	return ids
}

func (c Catalog) matchesLegacyProgram(f ExamFilter, program, degree string) bool {
	if len(f.legacyPrograms) == 0 || slices.Contains(f.legacyPrograms, "all") || slices.Contains(f.legacyPrograms, program) {
		return true
	}
	for _, q := range c.qualifications {
		if q.program == program && q.degree == DegreeValue(degree) && slices.Contains(f.legacyPrograms, q.legacy) {
			return true
		}
	}
	return false
}

func (s *Exams) SubmissionMailPreference(ctx context.Context, userID int64) (enabled, permitted bool, err error) {
	role, err := accountRole(ctx, s.db, userID)
	if err != nil {
		return false, false, err
	}
	if !canReview(role) {
		return false, false, nil
	}
	preference, err := database.New(s.db).ExamMailPreference(ctx, userID)
	return preference != 0, true, err
}

func (s *Exams) SaveSubmissionMailPreference(ctx context.Context, userID int64, enabled bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireReviewer(ctx, tx, userID); err != nil {
		return err
	}
	queries := database.New(tx)
	if enabled {
		err = queries.ExamSubscribeMail(ctx, userID)
	} else {
		err = queries.ExamUnsubscribeMail(ctx, userID)
		if err == nil {
			err = queries.ExamClearUserMail(ctx, userID)
		}
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Audit(ctx, "submission.mail_preference", "success", userID, slog.Bool("enabled", enabled))
	return nil
}

type SubmissionMailer interface {
	SendSubmissionEmail(to, name, submissionID string) error
}

type SubmissionDecisionMailer interface {
	SendSubmissionDecisionEmail(to, name, submissionID string, approved bool) error
}

func (s *Exams) DeliverSubmissionDecisionMail(ctx context.Context, mailer SubmissionDecisionMailer) error {
	queries := database.New(s.db)
	if err := queries.ExamPruneDecisionMail(ctx); err != nil {
		return err
	}
	rows, err := queries.ExamDecisionMailBatch(ctx)
	if err != nil {
		return err
	}
	var pending []submissionMessage
	for _, row := range rows {
		pending = append(pending, submissionMessage{id: row.ID, userID: row.UserID, submissionID: row.SubmissionID, to: row.Email, name: row.Name, status: Status(row.Status)})
	}
	return s.deliverMail(ctx, "submission.decision_mail", "submission decision mail", pending, func(m submissionMessage, publicID string) error {
		return mailer.SendSubmissionDecisionEmail(m.to, m.name, publicID, m.status == Approved)
	}, func(m submissionMessage) error {
		return queries.ExamAckDecisionMail(ctx, m.id)
	})
}

func (s *Exams) DeliverSubmissionMail(ctx context.Context, mailer SubmissionMailer) error {
	queries := database.New(s.db)
	if err := queries.ExamPruneReviewerMail(ctx); err != nil {
		return err
	}
	rows, err := queries.ExamReviewerMailBatch(ctx)
	if err != nil {
		return err
	}
	var pending []submissionMessage
	for _, row := range rows {
		pending = append(pending, submissionMessage{userID: row.UserID, submissionID: row.SubmissionID, to: row.Email, name: row.Name})
	}
	return s.deliverMail(ctx, "submission.mail", "submission mail", pending, func(m submissionMessage, publicID string) error {
		return mailer.SendSubmissionEmail(m.to, m.name, publicID)
	}, func(m submissionMessage) error {
		return queries.ExamAckReviewerMail(ctx, database.ExamAckReviewerMailParams{SubmissionID: m.submissionID, UserID: m.userID})
	})
}

type submissionMessage struct {
	id, userID             int64
	submissionID, to, name string
	status                 Status
}

func (s *Exams) deliverMail(ctx context.Context, event, label string, pending []submissionMessage, send func(submissionMessage, string) error, acknowledge func(submissionMessage) error) error {
	var failures []error
	for _, m := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		id, err := publicid.Lookup(ctx, s.db, "submissions", m.submissionID)
		if err != nil {
			return err
		}
		if err := send(m, id); err != nil {
			audit.Audit(ctx, event, "smtp_failed", m.userID, slog.String("submission_id", id))
			failures = append(failures, fmt.Errorf("deliver %s: %w", label, err))
			continue
		}
		if err := acknowledge(m); err != nil {
			return err
		}
		audit.Audit(ctx, event, "smtp_accepted", m.userID, slog.String("submission_id", id))
	}
	return errors.Join(failures...)
}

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

func (s *Exams) Regulations(ctx context.Context) (RegulationDirectory, error) {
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

func (s *Exams) ImportRegulationDocuments(ctx context.Context, directory string) error {
	provider, ok := s.storage.(writableStorage)
	if !ok {
		return ErrStorage
	}
	queries := database.New(s.db)
	documents := map[string]bool{}
	for _, source := range regulationSources() {
		all := append([]RegulationDocument{source.PO, source.Handbook}, source.Amendments...)
		all = append(all, source.Additional...)
		for _, d := range all {
			documents[d.URL] = true
		}
	}
	for source := range documents {
		u, err := url.Parse(source)
		if err != nil {
			return err
		}
		filename := filepath.Base(u.Path)
		data, err := os.ReadFile(filepath.Join(directory, filename))
		if err != nil {
			return err
		}
		if len(data) > MaxPDFBytes || !bytes.HasPrefix(data, []byte("%PDF-")) {
			return fmt.Errorf("invalid PDF: %s", filename)
		}
		digest := sha256.Sum256(data)
		checksum := hex.EncodeToString(digest[:])
		snapshot, err := queries.ExamRegulationSnapshot(ctx, source)
		if err == nil {
			if snapshot.Sha256 != checksum {
				return fmt.Errorf("snapshot differs: %s", filename)
			}
			if err := verifyStoredObject(ctx, s.storage, snapshot.BlobKey, checksum, snapshot.Nbytes); err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id := publicid.New()
		key := "regulations/" + storage.NewObjectToken() + "/" + filename
		if err = provider.Upload(ctx, key, bytes.NewReader(data), int64(len(data)), "application/pdf"); err != nil {
			_ = provider.Delete(ctx, key)
			return err
		}
		err = queries.ExamInsertRegulationDocument(ctx, database.ExamInsertRegulationDocumentParams{
			ID: id, SourceUrl: source, Filename: filename, BlobKey: key, Sha256: checksum, Nbytes: int64(len(data)),
		})
		if err != nil {
			return errors.Join(err, provider.Delete(ctx, key))
		}
	}
	return nil
}

func (s *Exams) RegulationDocument(ctx context.Context, id string) (*storage.Object, string, error) {
	document, err := database.New(s.db).ExamRegulationDocument(ctx, id)
	if err != nil {
		return nil, "", err
	}
	object, err := s.storage.GetObject(ctx, document.BlobKey)
	return object, document.Filename, err
}

func (s *Exams) storedRegulationSources(ctx context.Context) ([]RegulationSource, error) {
	rows, err := database.New(s.db).ExamRegulationLinks(ctx)
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, row := range rows {
		links[row.SourceUrl] = "/admin/regulation-documents/" + row.ID
	}
	sources := regulationSources()
	replace := func(d *RegulationDocument) {
		if link := links[d.URL]; link != "" {
			d.URL = link
		}
	}
	for i := range sources {
		source := &sources[i]
		replace(&source.PO)
		replace(&source.Handbook)
		for j := range source.Amendments {
			replace(&source.Amendments[j])
		}
		for j := range source.Additional {
			replace(&source.Additional[j])
		}
	}
	return sources, nil
}

type RegulationDocument struct {
	Title, URL, Date string
}

type RegulationSource struct {
	Program, Degree, Version                   string
	PO, Handbook                               RegulationDocument
	Amendments                                 []RegulationDocument
	SourceURL, HandbookSourceURL, FrameworkURL string
	Note                                       string
	Additional                                 []RegulationDocument
}

const regulationsChecked = "2026-10-25"

func (s RegulationSource) CheckedAt() string { return regulationsChecked }

const whsInfo = "https://www.w-hs.de/informatik/info-center/"
const whsFiles = "https://www.w-hs.de/fileadmin/Oeffentlich/"

func officialNotice(year, filename string) string {
	return whsFiles + "Praesidium/Amtsblatt/Amtliche_Mitteilung_" + year + "/" + filename
}

func regulationSources() []RegulationSource {
	am2024 := officialNotice("2024", "Amtsblatt_2024_Nr_34_vom_171224.pdf")
	amMarch2025 := officialNotice("2025", "AM_2025_04_vom_18032025.pdf")
	amJuly2025 := officialNotice("2025", "AM_2025_35_vom_160725.pdf")
	amFebruary2026 := officialNotice("2026", "AM_2026_05_vom_24022026.pdf")
	amJune2026 := officialNotice("2026", "AM_2026_13_vom_01062026.pdf")
	amJuly2026 := officialNotice("2026", "AM_2026_17_vom_27072026.pdf")
	amSeptember2026 := officialNotice("2026", "AM_2026_24_vom_16092026.pdf")
	amOctober2023 := officialNotice("2023", "Amtsblatt_2023_Nr_27_vom_04-10-2023.pdf")
	base := whsFiles + "Fachbereich-3/informatik/studiengaenge/"
	var result []RegulationSource
	for _, row := range []struct {
		program, degree, code, handbookDate string
		amendments                          []string
	}{
		{"Informatik", "Bachelor", "IN", "2026-10-09", []string{am2024, amMarch2025, amJuly2025, amFebruary2026, amSeptember2026}},
		{"Wirtschaftsinformatik", "Bachelor", "WI", "2026-10-09", []string{am2024, amMarch2025, amJuly2025, amFebruary2026, amJune2026, amJuly2026, amSeptember2026}},
		{"Informatik", "Master", "IN", "2026-09-22", []string{am2024, amMarch2025, amJune2026, amSeptember2026}},
		{"Internet-Sicherheit", "Master", "IS", "2026-09-22", []string{amOctober2023, am2024, amMarch2025, amJuly2025, amJune2026, amSeptember2026}},
		{"Medieninformatik", "Master", "MI", "2026-09-22", []string{amJune2026, amSeptember2026}},
		{"Wirtschaftsinformatik", "Master", "WI", "2026-09-22", []string{amMarch2025, amJune2026, amSeptember2026}},
	} {
		prefix, suffix, section := "BPO", "BA", "bachelor"
		framework := "studium-2023/bachelor-rpo/"
		if row.degree == "Master" {
			prefix, suffix, section = "MPO", "MA", "master"
			framework = "studium-2023/master/rpo/"
		}
		source := RegulationSource{Program: row.program, Degree: row.degree, Version: "2023",
			PO:        RegulationDocument{Title: "Prüfungsordnung", URL: base + "pruefungsordnungen/PO_2023/" + prefix + "_" + row.code + "_2023.pdf", Date: "2023-05-03"},
			Handbook:  RegulationDocument{Title: "Modulhandbuch", URL: base + "modulhandbuecher/PO_2023/MHB_2023_" + row.code + "_" + suffix + ".pdf", Date: row.handbookDate},
			SourceURL: whsInfo + "studium-2023/" + section + "-pos/", HandbookSourceURL: whsInfo + "studium-2023/studienverlauf-" + section + "/", FrameworkURL: whsInfo + framework}
		for _, url := range row.amendments {
			source.Amendments = append(source.Amendments, RegulationDocument{Title: "Änderungssatzung", URL: url})
		}
		result = append(result, source)
	}
	result = append(result, RegulationSource{Program: "Informatik und Design", Degree: "Bachelor", Version: "2023",
		PO:         RegulationDocument{Title: "Prüfungsordnung", URL: officialNotice("2025", "AM_2025_17_vom_170625.pdf"), Date: "2025-01-08"},
		Handbook:   RegulationDocument{Title: "Modulhandbuch", URL: base + "modulhandbuecher/PO_2023/MHB_2023_ID_BA.pdf", Date: "2026-09-22"},
		Amendments: []RegulationDocument{{Title: "Änderungssatzung", URL: amJuly2025}},
		SourceURL:  whsInfo + "studium-2023/bachelor-pos/", HandbookSourceURL: whsInfo + "studium-2023/studienverlauf-bachelor/", FrameworkURL: whsInfo + "studium-2023/bachelor-rpo/",
		Note: "Die WHS führt diesen Studiengang unter PO 2023. Die verlinkte Prüfungsordnung ist vom 08.01.2025; das Modulhandbuch bezeichnet sich weiterhin als PO 2023."})
	legacy := RegulationSource{Program: "Medieninformatik", Degree: "Bachelor", Version: "2016",
		PO:        RegulationDocument{Title: "Prüfungsordnung", URL: base + "pruefungsordnungen/PO_2016/BPO_Medieninformatik_2016.pdf"},
		Handbook:  RegulationDocument{Title: "Modulhandbuch", URL: base + "modulhandbuecher/PO_2016/2016_MHB_MI_BA.pdf", Date: "2025-09-17"},
		SourceURL: whsInfo + "studium-2016/bpo/", HandbookSourceURL: whsInfo + "studium-2016/studienverlauf-bachelor/", FrameworkURL: whsInfo + "studium-2023/bachelor-rpo/",
		Note:       "Für Medieninformatik Bachelor veröffentlicht die WHS eine Auslaufordnung. Die darin genannten Fristen sind zu beachten.",
		Additional: []RegulationDocument{{Title: "Auslaufordnung", URL: officialNotice("2025", "AM_2025_10_vom_170425.pdf"), Date: "2025-04-17"}}}
	for _, item := range [][2]string{
		{"2018", "AM_2018_Nr.3_vom_07-03-2018.pdf"},
		{"2019", "AM_2019_Nr._2_vom_18.01.2019.pdf"},
		{"2019", "AM_Nr._8_vom_22.03.2019.pdf"},
		{"2020", "AM_2020_Nr._6_vom_13-03-2020.pdf"},
		{"2020", "Am_2020_Nr-19_vom_14-05-2020.pdf"},
		{"2021", "Amtsblatt_2021_Nr._1_vom_21-01-2021.pdf"},
		{"2021", "Amtsblatt_2021_Nr_28_vom_18-08-2021.pdf"},
		{"2025", "AM_2025_22_vom_300625.pdf"},
	} {
		legacy.Amendments = append(legacy.Amendments, RegulationDocument{Title: "Änderungssatzung", URL: officialNotice(item[0], item[1])})
	}
	return append(result, legacy)
}

const ModulesPerPage = 20

type ModuleFilter struct {
	Query, Program, Degree string
}

type ModulePage struct {
	Modules      []Module
	Total, Pages int
}

func (s *Exams) ModuleCatalog(ctx context.Context) (Catalog, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, err
	}
	defer tx.Rollback()
	result := Catalog{modules: []Module{}}
	if err := result.loadPrograms(ctx, tx); err != nil {
		return Catalog{}, err
	}
	if err := result.loadModules(ctx, tx, nil); err != nil {
		return Catalog{}, err
	}
	result.sortFilters()
	if err := tx.Commit(); err != nil {
		return Catalog{}, err
	}
	return result, nil
}

func (c *Catalog) loadModules(ctx context.Context, db database.DBTX, versions map[int64][]string) error {
	records, err := database.New(db).ListArchiveModules(ctx)
	if err != nil {
		return err
	}
	for _, record := range records {
		id, err := lookupID(ctx, db, "modules", record.ID)
		if err != nil {
			return err
		}
		module := Module{ID: id, ProgramID: c.qualifications[record.ProgramID].program, Title: record.Name, Program: record.ProgramName, StudyProgram: record.StudyProgram, Degree: record.Degree, versions: versions[record.ProgramID]}
		c.modules = append(c.modules, module)
		_, degree := module.Qualification()
		c.programs = appendUnique(c.programs, module.ProgramID)
		c.degrees = appendUnique(c.degrees, DegreeValue(degree))
	}
	return nil
}

func (c Catalog) ModulePage(filter ModuleFilter, number int) (ModulePage, bool) {
	query := strings.ToLower(strings.TrimSpace(filter.Query))
	var records []Module
	for _, module := range c.modules {
		_, degree := module.Qualification()
		if !strings.Contains(strings.ToLower(module.Title), query) ||
			filter.Program != "" && module.ProgramID != filter.Program ||
			filter.Degree != "" && DegreeValue(degree) != filter.Degree {
			continue
		}
		records = append(records, module)
	}
	slices.SortFunc(records, func(a, b Module) int {
		for _, pair := range [][2]string{{a.Title, b.Title}, {a.StudyProgram, b.StudyProgram}, {a.Degree, b.Degree}, {a.ID, b.ID}} {
			if order := strings.Compare(strings.ToLower(pair[0]), strings.ToLower(pair[1])); order != 0 {
				return order
			}
		}
		return 0
	})
	page := ModulePage{Total: len(records), Pages: max(1, (len(records)+ModulesPerPage-1)/ModulesPerPage)}
	if number < 1 || number > page.Pages {
		return page, false
	}
	start := (number - 1) * ModulesPerPage
	page.Modules = records[start:min(start+ModulesPerPage, len(records))]
	return page, true
}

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

func (s *Exams) StudyPrograms(ctx context.Context) (StudyProgramDirectory, error) {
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

func (s *Exams) Revision(ctx context.Context, userID int64, value string) (SubmissionDraft, error) {
	entryID, err := resolveIntID(ctx, s.db, "documents", value)
	if err != nil {
		return SubmissionDraft{}, ErrNotFound
	}
	entry, err := canonicalEntry(ctx, s.db, entryID)
	if errors.Is(err, sql.ErrNoRows) {
		return SubmissionDraft{}, ErrNotFound
	}
	if err != nil {
		return SubmissionDraft{}, err
	}
	latest, err := database.New(s.db).GetLatestByGroupId(ctx, entry.GroupID)
	if errors.Is(err, sql.ErrNoRows) {
		return SubmissionDraft{}, ErrNotFound
	}
	if err != nil {
		return SubmissionDraft{}, err
	}
	moduleID, err := lookupID(ctx, s.db, "modules", latest.ModuleID)
	if err != nil {
		return SubmissionDraft{}, err
	}
	documentID, err := lookupID(ctx, s.db, "documents", latest.ID)
	if err != nil {
		return SubmissionDraft{}, err
	}
	submission := SubmissionDraft{ModuleID: moduleID, Version: latest.Version, Date: latest.ExamDate, RevisionOf: documentID}
	submission.Assignments, err = assignments(ctx, s.db, latest.ID)
	if err != nil {
		return SubmissionDraft{}, err
	}
	if latest.Comment != nil {
		submission.Comment = *latest.Comment
	}
	if _, err := prepare(ctx, s.db, userID, submission); err != nil {
		return SubmissionDraft{}, err
	}
	return submission, nil
}

func resolveSubmission(ctx context.Context, db database.DBTX, value string) (string, error) {
	id, err := publicid.Resolve(ctx, db, "submissions", value)
	if err != nil {
		return "", ErrNotFound
	}
	return id, nil
}

func verifyStoredObject(ctx context.Context, storage Storage, key, checksum string, size int64) error {
	object, err := storage.GetObject(ctx, key)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(object, size+1))
	err = errors.Join(err, object.Close())
	if err != nil {
		return err
	}
	if n != size || hex.EncodeToString(hash.Sum(nil)) != checksum {
		return fmt.Errorf("%w: checksum or size mismatch for %s", ErrStorage, key)
	}
	return nil
}

func DegreeValue(label string) string { return strings.ToLower(label) }

func DegreeLabel(value string) string {
	switch value {
	case "bachelor":
		return "Bachelor"
	case "master":
		return "Master"
	default:
		return value
	}
}
