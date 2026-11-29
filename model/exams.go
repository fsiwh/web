package model

import (
	"bytes"
	"cmp"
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

const (
	MaxUploadBytes       = 32 << 20
	RegulationsPerPage   = 20
	ModulesPerPage       = 20
	StudyProgramsPerPage = 20
	regulationsChecked   = "2026-10-25"
	whsInfo              = "https://www.w-hs.de/informatik/info-center/"
	whsFiles             = "https://www.w-hs.de/fileadmin/Oeffentlich/"
)

type Status string

const (
	Draft    Status = "draft"
	Pending  Status = "pending"
	Approved Status = "approved"
	Rejected Status = "rejected"
)

type Storage interface {
	GetObject(context.Context, string) (*storage.Object, error)
}

type writableStorage interface {
	Storage
	Upload(context.Context, string, io.Reader, int64, string) error
	Delete(context.Context, string) error
}

type SubmissionMailer interface {
	SendSubmissionEmail(to, name, submissionID string) error
}

type SubmissionDecisionMailer interface {
	SendSubmissionDecisionEmail(to, name, submissionID string, approved bool) error
}

type Exams struct {
	db      *sql.DB
	q       *database.Queries
	storage Storage
}

func NewExams(db *sql.DB, storage Storage) *Exams {
	return &Exams{db: db, q: database.New(db), storage: storage}
}

type Exam struct {
	Title, Program, Version, Date, Description string
	Pages                                      int
	Degree, ModuleID, ProgramID, ID            string
	Bytes, OwnerID                             int64
	Number                                     int
	Assignments                                []Assignment
	programs, degrees, versions                []string
}

func (e Exam) CanRevise(userID int64, role string) bool {
	return e.ID != "" && userID != 0 && (e.OwnerID == userID || isEditorial(role))
}

type ExamFilter struct {
	Query                                       string
	Programs, Versions, Degrees, legacyPrograms []string
}

type Module struct {
	ID, Title, ProgramID, Program, StudyProgram, Degree string
	Exams                                               []Exam
	versions                                            []string
}

func (m Module) Qualification() (string, string) {
	if m.StudyProgram != "" && m.Degree != "" {
		return m.StudyProgram, m.Degree
	}
	return ProgramName(m.Program)
}

type Assignment struct {
	ModuleID, ProgramID, Version, Title, Program, Degree string
}

func (a Assignment) Key() string { return a.ModuleID + "|" + a.Version }

type Submission struct {
	ID, Name, Title, Program, ModuleID, Version, Date, Comment, RevisionOf string
	UserID                                                                 int64
	UserPublicID, CreatedAt, EditToken                                     string
	Status                                                                 Status
	SubmittedAt, ReviewedAt                                                *string
	Documents                                                              []Exam
	Count, ModuleCount                                                     int
	Assignments                                                            []Assignment
	SharedAssignments                                                      bool
}

type SubmissionDraft struct {
	ModuleID, Version, Date, Comment, RevisionOf string
	SubmissionID                                 string `json:"RequestID"`
	Documents                                    [][]byte
	Assignments                                  []Assignment
}

func (s SubmissionDraft) comment() *string {
	if v := strings.TrimSpace(s.Comment); v != "" {
		return &v
	}
	return nil
}

func (s SubmissionDraft) placements() []Assignment {
	if len(s.Assignments) > 0 {
		return s.Assignments
	}
	return []Assignment{{ModuleID: s.ModuleID, Version: s.Version}}
}

type ValidationErrors map[string]string

func (e ValidationErrors) Error() string { return "Prüfe die Angaben im Formular." }

func (s SubmissionDraft) Validate() ValidationErrors {
	res := ValidationErrors{}
	if len(s.Assignments) > 1024 {
		res["module_id"] = "Wähle höchstens 1024 Zuordnungen aus."
	}
	if len(s.Assignments) == 0 && s.ModuleID == "" {
		res["module_id"] = "Wähle ein Modul aus."
	}
	if len(s.Assignments) == 0 && s.Version == "" {
		res["version"] = "Wähle eine Prüfungsordnung aus."
	}
	if date, err := time.Parse("2006-01-02", s.Date); err != nil || date.Year() < 1900 || date.Year() > 2100 {
		res["date"] = "Gib ein gültiges Prüfungsdatum zwischen 1900 und 2100 ein."
	}
	if len(s.Documents) == 0 && s.SubmissionID == "" {
		res["files"] = "Wähle eine Datei aus."
	}
	total := 0
	for _, doc := range s.Documents {
		if msg := PDFError(doc); msg != "" {
			res["files"] = msg
			break
		}
		total += len(doc)
	}
	if total > MaxUploadBytes || len(s.Documents) > 1 {
		res["files"] = "Wähle genau eine Datei aus."
	}
	if s.RevisionOf != "" && len(s.Documents) != 1 && !(s.SubmissionID != "" && len(s.Documents) == 0) {
		res["files"] = "Wähle genau eine Datei für die neue Revision aus."
	}
	return res
}

type UploadResult struct {
	ModuleID     string
	SubmissionID string `json:"RequestID"`
	IDs          []string
}

type qualification struct{ program, legacy, degree string }

type Catalog struct {
	exams                       []Exam
	modules                     []Module
	programs, versions, degrees []string
	programLabels               map[string]string
	qualifications              map[int64]qualification
}

func (c Catalog) Programs() []string { return slices.Clone(c.programs) }
func (c Catalog) Versions() []string { return slices.Clone(c.versions) }
func (c Catalog) Degrees() []string  { return slices.Clone(c.degrees) }

func (c Catalog) ProgramLabel(id string) string {
	if label := c.programLabels[id]; label != "" {
		return label
	}
	return id
}

func appendUnique(values []string, value string) []string {
	if value != "" && !slices.Contains(values, value) {
		return append(values, value)
	}
	return values
}

var degreeSuffixes = []struct{ value, degree string }{
	{" (B. Sc.)", "Bachelor"}, {" (M. Sc.)", "Master"},
	{" (B.Sc.)", "Bachelor"}, {" (M.Sc.)", "Master"},
}

func ProgramName(name string) (string, string) {
	for _, s := range degreeSuffixes {
		if base, ok := strings.CutSuffix(name, s.value); ok {
			return base, s.degree
		}
	}
	return name, ""
}

func splitQualification(program, degree string) (string, string) {
	if degree == "" {
		return ProgramName(program)
	}
	return program, degree
}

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

func mergeExam(target *Exam, value Exam) {
	for _, a := range value.Assignments {
		if !slices.ContainsFunc(target.Assignments, func(x Assignment) bool { return x.ModuleID == a.ModuleID && x.Version == a.Version }) {
			target.Assignments = append(target.Assignments, a)
		}
	}
	if target.programs == nil {
		target.programs, target.degrees, target.versions = []string{target.Program}, []string{target.Degree}, []string{target.Version}
	}
	target.programs = appendUnique(target.programs, value.Program)
	target.degrees = appendUnique(target.degrees, value.Degree)
	target.versions = appendUnique(target.versions, value.Version)
	target.Program = strings.Join(target.programs, ", ")
	target.Degree = strings.Join(target.degrees, ", ")
	target.Version = strings.Join(target.versions, ", ")
}

func (c Catalog) ExamModules() []Module {
	modules := make([]Module, 0)
	indices := make(map[string]int)
	titleID := make(map[string]string, len(c.modules))
	for _, m := range c.modules {
		if _, exists := titleID[m.Title]; !exists {
			titleID[m.Title] = m.ID
		}
	}
	for _, exam := range c.exams {
		key := exam.ModuleID
		if c.modules != nil {
			key = exam.Title
		}
		idx, exists := indices[key]
		if !exists {
			idx = len(modules)
			indices[key] = idx
			modID := exam.ModuleID
			if id, ok := titleID[exam.Title]; ok {
				modID = id
			}
			modules = append(modules, Module{ID: modID, Title: exam.Title})
		}
		if i := slices.IndexFunc(modules[idx].Exams, func(e Exam) bool { return exam.ID != "" && e.ID == exam.ID }); i >= 0 {
			mergeExam(&modules[idx].Exams[i], exam)
		} else {
			modules[idx].Exams = append(modules[idx].Exams, exam)
		}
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

func (c Catalog) sortFilters() {
	slices.SortFunc(c.programs, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(c.ProgramLabel(a)), strings.ToLower(c.ProgramLabel(b))), strings.Compare(a, b))
	})
	slices.Sort(c.degrees)
	slices.Sort(c.versions)
	slices.Reverse(c.versions)
}

func (s *Exams) loadCatalog(ctx context.Context, withVersions bool) (Catalog, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, err
	}
	defer tx.Rollback()
	result := Catalog{modules: []Module{}}
	if err := result.loadPrograms(ctx, tx); err != nil {
		return Catalog{}, err
	}
	var qualVersions map[int64][]string
	if withVersions {
		q := database.New(tx)
		versions, err := q.ListProgramVersions(ctx)
		if err != nil {
			return Catalog{}, err
		}
		qualVersions = map[int64][]string{}
		for _, v := range versions {
			result.versions = appendUnique(result.versions, v.Name)
			qualVersions[v.ProgramID] = appendUnique(qualVersions[v.ProgramID], v.Name)
		}
		published, err := q.ListPublishedExamVersions(ctx)
		if err != nil {
			return Catalog{}, err
		}
		for _, v := range published {
			result.versions = appendUnique(result.versions, v)
		}
	}
	if err := result.loadModules(ctx, tx, qualVersions); err != nil {
		return Catalog{}, err
	}
	result.sortFilters()
	return result, tx.Commit()
}

func (s *Exams) CatalogOptions(ctx context.Context) (Catalog, error) { return s.loadCatalog(ctx, true) }
func (s *Exams) ModuleCatalog(ctx context.Context) (Catalog, error)  { return s.loadCatalog(ctx, false) }

func parseExamDate(value string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", time.RFC3339, "02.01.2006"} {
		if date, err := time.Parse(layout, value); err == nil {
			return date, nil
		}
	}
	return time.Time{}, errors.New("invalid exam date")
}

type bufferedObject struct{ *bytes.Reader }

func (bufferedObject) Close() error { return nil }

func canDownload(status Status, ownerID, userID int64, role string) bool {
	return status == Approved || ownerID == userID || status != Draft && isEditorial(role)
}

func (s *Exams) Open(ctx context.Context, userID int64, value string) (*storage.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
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
	download, err := s.q.ExamDownload(ctx, id)
	if err != nil {
		return nil, notFound(err)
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
	if readErr = errors.Join(readErr, object.Close()); readErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrStorage, readErr)
	}
	if int64(len(contents)) != size || verify && sha256Hex(contents) != download.Checksum {
		return nil, fmt.Errorf("%w: stored checksum or size differs", ErrStorage)
	}
	if role, err = accountRole(ctx, s.db, userID); err != nil {
		return nil, err
	}
	access, err := s.q.ExamDownloadAccess(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	if !canDownload(Status(access.Status), access.UserID, userID, role) {
		return nil, ErrNotFound
	}
	return &storage.Object{ReadCloser: bufferedObject{Reader: bytes.NewReader(contents)}, Info: object.Info}, nil
}

func accountRole(ctx context.Context, db database.DBTX, userID int64) (string, error) {
	role, err := database.New(db).ExamAccountRole(ctx, userID)
	return role, mapNoRows(err, ErrForbidden)
}

func requireReviewer(ctx context.Context, db database.DBTX, userID int64) error {
	role, err := accountRole(ctx, db, userID)
	if err == nil && !isEditorial(role) {
		return ErrForbidden
	}
	return err
}

func requireAccess(ctx context.Context, db database.DBTX, userID int64, reviewer bool) error {
	if reviewer {
		return requireReviewer(ctx, db, userID)
	}
	_, err := accountRole(ctx, db, userID)
	return err
}

func lockForReview(ctx context.Context, tx *sql.Tx, userID int64, submissionID string) error {
	if err := database.New(tx).ExamLockSubmission(ctx, submissionID); err != nil {
		return err
	}
	return requireReviewer(ctx, tx, userID)
}

func (s *Exams) Submission(ctx context.Context, userID int64, value string, reviewer bool) (Submission, error) {
	value, err := resolveStringID(ctx, s.db, "submissions", value)
	if err != nil {
		return Submission{}, err
	}
	if err := requireAccess(ctx, s.db, userID, reviewer); err != nil {
		return Submission{}, err
	}
	header, err := s.q.ExamSubmissionHeader(ctx, value)
	if err != nil {
		return Submission{}, notFound(err)
	}
	res := Submission{
		ID: header.ID, UserID: header.UserID, Status: Status(header.Status),
		CreatedAt: header.CreatedAt, SubmittedAt: header.SubmittedAt, ReviewedAt: header.ReviewedAt, Name: header.Name,
	}
	if (reviewer && res.Status == Draft) || (!reviewer && res.UserID != userID) {
		return Submission{}, ErrNotFound
	}
	if header.RevisionOf != nil {
		if res.RevisionOf, err = lookupID(ctx, s.db, "documents", *header.RevisionOf); err != nil {
			return Submission{}, err
		}
	}
	rows, err := s.q.ExamSubmissionDocuments(ctx, &value)
	if err != nil {
		return Submission{}, err
	}
	if len(rows) == 0 {
		return Submission{}, ErrNotFound
	}
	res.Count, res.SharedAssignments = len(rows), true
	for i, row := range rows {
		modPub, err := lookupID(ctx, s.db, "modules", row.ModuleID)
		if err != nil {
			return Submission{}, err
		}
		docPub, err := lookupID(ctx, s.db, "documents", row.ID)
		if err != nil {
			return Submission{}, err
		}
		selected, err := assignments(ctx, s.db, row.ID)
		if err != nil {
			return Submission{}, err
		}
		res.ModuleID, res.Program, res.Version, res.Date, res.Comment = modPub, row.Program, row.Version, row.ExamDate, row.Comment
		res.Documents = append(res.Documents, Exam{ID: docPub, ModuleID: modPub, Title: row.Title, Date: row.ExamDate, Bytes: row.Nbytes, Number: i + 1, Assignments: selected})
		if i == 0 {
			res.Assignments = selected
		} else if !slices.EqualFunc(res.Assignments, selected, func(a, b Assignment) bool { return a.ModuleID == b.ModuleID && a.Version == b.Version }) {
			res.SharedAssignments = false
		}
	}
	var titles []string
	for _, a := range res.Assignments {
		titles = appendUnique(titles, a.Title)
	}
	res.Title = strings.Join(titles, ", ")
	if reviewer {
		if res.EditToken, err = submissionEditToken(ctx, s.db, value); err != nil {
			return Submission{}, err
		}
	}
	if res.ID, err = publicid.Lookup(ctx, s.db, "submissions", res.ID); err != nil {
		return Submission{}, err
	}
	if res.UserPublicID, err = lookupID(ctx, s.db, "users", res.UserID); err != nil {
		return Submission{}, err
	}
	return res, nil
}

func (s *Exams) Submissions(ctx context.Context, userID int64, reviewer bool) ([]Submission, error) {
	if err := requireAccess(ctx, s.db, userID, reviewer); err != nil {
		return nil, err
	}
	params := database.ExamSubmissionsParams{UserID: userID}
	if reviewer {
		params.Reviewer = 1
	}
	rows, err := s.q.ExamSubmissions(ctx, params)
	if err != nil {
		return nil, err
	}
	result := make([]Submission, 0, len(rows))
	for _, row := range rows {
		id, err := publicid.Lookup(ctx, s.db, "submissions", row.ID)
		if err != nil {
			return nil, err
		}
		userPub, err := lookupID(ctx, s.db, "users", row.UserID)
		if err != nil {
			return nil, err
		}
		result = append(result, Submission{
			ID: id, UserID: row.UserID, UserPublicID: userPub, Status: Status(row.Status),
			CreatedAt: row.CreatedAt, SubmittedAt: row.SubmittedAt, Name: row.Name,
			Title: row.Title, Count: int(row.DocumentCount), ModuleCount: int(row.ModuleCount),
		})
	}
	return result, nil
}

func (s *Exams) Submit(ctx context.Context, userID int64, value string) error {
	publicID := value
	value, err := resolveStringID(ctx, s.db, "submissions", value)
	if err != nil {
		return err
	}
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if _, err := accountRole(ctx, tx, userID); err != nil {
			return err
		}
		status, err := q.ExamOwnedSubmissionStatus(ctx, database.ExamOwnedSubmissionStatusParams{ID: value, UserID: userID})
		if err != nil {
			return notFound(err)
		}
		if Status(status) == Pending {
			return nil
		}
		if Status(status) != Draft {
			return ErrConflict
		}
		if err := q.ExamMarkPending(ctx, value); err != nil {
			return err
		}
		return q.ExamQueueReviewerMail(ctx, value)
	}); err != nil {
		return err
	}
	audit.Audit(ctx, "submission.submitted", "success", userID, slog.String("submission_id", publicID))
	return nil
}

func (s *Exams) Review(ctx context.Context, userID int64, value string, approve bool) error {
	return s.review(ctx, userID, value, approve, nil)
}

func (s *Exams) ReviewVersion(ctx context.Context, userID int64, value string, approve bool, expectedToken string) error {
	return s.review(ctx, userID, value, approve, &expectedToken)
}

func (s *Exams) review(ctx context.Context, userID int64, value string, approve bool, expectedToken *string) error {
	publicID := value
	value, err := resolveStringID(ctx, s.db, "submissions", value)
	if err != nil {
		return err
	}
	target := Rejected
	if approve {
		target = Approved
	}
	var prevStatus Status
	var changed bool
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if err := lockForReview(ctx, tx, userID, value); err != nil {
			return err
		}
		state, err := q.ExamReviewState(ctx, value)
		if err != nil {
			return notFound(err)
		}
		if expectedToken != nil {
			if err := checkEditToken(ctx, tx, value, *expectedToken); err != nil {
				return err
			}
		}
		prevStatus = Status(state.Status)
		if prevStatus == target {
			return nil
		}
		if prevStatus != Pending && prevStatus != Approved && prevStatus != Rejected {
			return ErrConflict
		}
		ids, err := q.ExamSubmissionEntries(ctx, &value)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return ErrNotFound
		}
		if approve {
			for _, id := range ids {
				if err := approveEntry(ctx, q, id, state.RevisionOf); err != nil {
					return err
				}
			}
		} else if prevStatus == Approved {
			for _, id := range ids {
				entry, err := q.GetExam(ctx, id)
				if err != nil {
					return err
				}
				if entry.IsLatest == 0 {
					continue
				}
				if err := q.ExamSetEntryLatest(ctx, database.ExamSetEntryLatestParams{ID: id, IsLatest: 0}); err != nil {
					return err
				}
				if err := q.ExamRestorePriorHead(ctx, database.ExamRestorePriorHeadParams{GroupID: entry.GroupID, EditVersion: entry.EditVersion, SubmissionID: value}); err != nil {
					return err
				}
			}
		}
		if err := q.ExamSetDecision(ctx, database.ExamSetDecisionParams{Status: string(target), UserID: &userID, ID: value}); err != nil {
			return err
		}
		if err := q.ExamQueueDecisionMail(ctx, database.ExamQueueDecisionMailParams{SubmissionID: value, Status: string(target)}); err != nil {
			return err
		}
		changed = true
		return nil
	}); err != nil {
		return err
	}
	if changed {
		audit.Audit(ctx, "submission.reviewed", "success", userID, slog.String("submission_id", publicID), slog.String("previous_status", string(prevStatus)), slog.String("status", string(target)))
	}
	return nil
}

func approveEntry(ctx context.Context, q *database.Queries, id int64, base *int64) error {
	entry, err := q.GetExam(ctx, id)
	if err != nil {
		return err
	}
	if newer, err := q.ExamHasNewerHead(ctx, database.ExamHasNewerHeadParams{GroupID: entry.GroupID, EditVersion: entry.EditVersion}); err != nil {
		return err
	} else if newer != 0 {
		return ErrConflict
	}
	if base == nil && entry.GroupID == entry.ID {
		existing, err := q.ExamMatchingDocument(ctx, database.ExamMatchingDocumentParams{
			ID: entry.ID, OwnerID: entry.UserID, Checksum: entry.Checksum, Nbytes: entry.Nbytes, ExamDate: entry.ExamDate, Comment: entry.Comment,
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if err := q.ExamCopyAssignments(ctx, database.ExamCopyAssignmentsParams{EntryID: id, SourceID: existing.ID}); err != nil {
				return err
			}
			if err := q.ExamAliasGroup(ctx, database.ExamAliasGroupParams{GroupID: entry.GroupID, CanonicalGroupID: existing.GroupID}); err != nil {
				return err
			}
			if err := q.ExamMoveEntryToGroup(ctx, database.ExamMoveEntryToGroupParams{GroupID: existing.GroupID, EditVersion: existing.NextVersion, ID: id}); err != nil {
				return err
			}
			entry.GroupID = existing.GroupID
		}
	}
	if base != nil {
		latest, err := q.GetLatestExamByGroup(ctx, entry.GroupID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && latest.ID != *base) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
	}
	if _, err := q.ExamModuleTitle(ctx, entry.ModuleID); err != nil {
		return mapNoRows(err, ErrConflict)
	}
	rows, err := q.ExamAssignments(ctx, id)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrConflict
	}
	for _, a := range rows {
		if _, err := q.ExamCheckPlacement(ctx, database.ExamCheckPlacementParams{ModuleID: a.ModuleID, Version: a.Version}); err != nil {
			return mapNoRows(err, ErrConflict)
		}
	}
	if err := q.ClearLatestExamByGroup(ctx, entry.GroupID); err != nil {
		return err
	}
	if err := q.ExamClearAliasHeads(ctx, entry.GroupID); err != nil {
		return err
	}
	return q.ExamSetEntryLatest(ctx, database.ExamSetEntryLatestParams{ID: id, IsLatest: 1})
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
	if err := json.NewEncoder(hash).Encode(rows); err != nil {
		return "", err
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

func (s *Exams) withStagedUpload(ctx context.Context, doc []byte, label string, commit func(*sql.Tx, *database.Queries, stagedObject) (UploadResult, error)) (result UploadResult, err error) {
	store, ok := s.storage.(writableStorage)
	if !ok {
		return result, ErrStorage
	}
	var attempts []string
	committed := false
	defer func() {
		if !committed {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			for _, key := range attempts {
				if cerr := store.Delete(cleanupCtx, key); cerr != nil {
					err = errors.Join(err, fmt.Errorf("remove uncommitted object: %w", cerr), enqueueBlobJob(cleanupCtx, s.q, key))
				}
			}
		}
	}()
	var object stagedObject
	if len(doc) > 0 {
		if object, err = stageObject(ctx, s.db, store, doc, &attempts); err != nil {
			return result, err
		}
	}
	result, err = withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (UploadResult, error) {
		return commit(tx, q, object)
	})
	if err != nil {
		return UploadResult{}, err
	}
	committed = true
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if cerr := s.CleanupBlobs(cleanupCtx); cerr != nil {
		log.Printf("Remove replaced %s object: %v", label, cerr)
	}
	return result, nil
}

func (s *Exams) EditSubmission(ctx context.Context, userID int64, submission SubmissionDraft, expected string) (UploadResult, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := requireReviewer(ctx, s.db, userID); err != nil {
		return UploadResult{}, err
	}
	if submission.SubmissionID == "" {
		return UploadResult{}, ErrNotFound
	}
	submission.RevisionOf = ""
	if fields := submission.Validate(); len(fields) > 0 {
		return UploadResult{}, fields
	}
	publicID := submission.SubmissionID
	var entryID int64
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		var err error
		if submission.SubmissionID, err = resolveStringID(ctx, tx, "submissions", submission.SubmissionID); err != nil {
			return err
		}
		if err := lockForReview(ctx, tx, userID, submission.SubmissionID); err != nil {
			return err
		}
		status, err := q.ExamSubmissionStatus(ctx, submission.SubmissionID)
		if err != nil {
			return notFound(err)
		}
		if Status(status) != Pending && Status(status) != Approved && Status(status) != Rejected {
			return ErrConflict
		}
		if err := checkEditToken(ctx, tx, submission.SubmissionID, expected); err != nil {
			return err
		}
		if _, err := prepare(ctx, tx, userID, submission); err != nil {
			return err
		}
		entries, err := q.ExamEditableEntries(ctx, &submission.SubmissionID)
		if err != nil {
			return err
		}
		if len(entries) != 1 || Status(status) == Approved && entries[0].IsLatest == 0 {
			return ErrConflict
		}
		entryID = entries[0].ID
		return nil
	}); err != nil {
		return UploadResult{}, err
	}
	var doc []byte
	if len(submission.Documents) > 0 {
		doc = submission.Documents[0]
	}
	res, err := s.withStagedUpload(ctx, doc, "exam", func(tx *sql.Tx, q *database.Queries, object stagedObject) (UploadResult, error) {
		if err := lockForReview(ctx, tx, userID, submission.SubmissionID); err != nil {
			return UploadResult{}, err
		}
		if err := checkEditToken(ctx, tx, submission.SubmissionID, expected); err != nil {
			return UploadResult{}, err
		}
		metadata, err := prepare(ctx, tx, userID, submission)
		if err != nil {
			return UploadResult{}, err
		}
		placements := submission.placements()
		if len(doc) > 0 {
			checksum, err := object.attach(ctx, tx)
			if err != nil {
				return UploadResult{}, err
			}
			if err := q.ExamReplaceEntryPDF(ctx, database.ExamReplaceEntryPDFParams{Checksum: checksum, Nbytes: object.size, ID: entryID}); err != nil {
				return UploadResult{}, err
			}
		}
		if err := q.ExamUpdateEntry(ctx, database.ExamUpdateEntryParams{
			ModuleID: metadata.moduleID, Version: placements[0].Version, ExamDate: submission.Date, Comment: submission.comment(), ID: entryID,
		}); err != nil {
			return UploadResult{}, err
		}
		if err := writeAssignments(ctx, tx, entryID, placements); err != nil {
			return UploadResult{}, err
		}
		if err := retireObjects(ctx, tx); err != nil {
			return UploadResult{}, err
		}
		documentID, err := lookupID(ctx, tx, "documents", entryID)
		if err != nil {
			return UploadResult{}, err
		}
		return UploadResult{SubmissionID: publicID, ModuleID: placements[0].ModuleID, IDs: []string{documentID}}, nil
	})
	if err != nil {
		return UploadResult{}, err
	}
	audit.Audit(ctx, "submission.edited", "success", userID, slog.String("submission_id", publicID))
	return res, nil
}

type prepared struct{ moduleID, groupID, editVersion, baseID int64 }

func prepare(ctx context.Context, db database.DBTX, userID int64, submission SubmissionDraft) (prepared, error) {
	role, err := accountRole(ctx, db, userID)
	if err != nil {
		return prepared{}, err
	}
	q := database.New(db)
	res := prepared{editVersion: 1}
	for i, a := range submission.placements() {
		moduleID, err := resolveIntID(ctx, db, "modules", a.ModuleID)
		if err != nil {
			return prepared{}, ValidationErrors{"module_id": "Wähle ein gültiges Modul aus."}
		}
		if _, err := q.ExamCheckPlacement(ctx, database.ExamCheckPlacementParams{ModuleID: moduleID, Version: a.Version}); errors.Is(err, sql.ErrNoRows) {
			return prepared{}, ValidationErrors{"module_id": "Wähle gültige Module und dazugehörige Prüfungsordnungen aus."}
		} else if err != nil {
			return prepared{}, err
		}
		if i == 0 {
			res.moduleID = moduleID
		}
	}
	if submission.RevisionOf == "" {
		return res, nil
	}
	parentID, err := resolveIntID(ctx, db, "documents", submission.RevisionOf)
	if err != nil {
		return prepared{}, ErrNotFound
	}
	parent, err := canonicalEntry(ctx, db, parentID)
	if err != nil {
		return prepared{}, notFound(err)
	}
	status, err := q.ExamParentStatus(ctx, parent.ID)
	if err != nil {
		return prepared{}, err
	}
	if status != "approved" {
		return prepared{}, ErrNotFound
	}
	ownerID, err := q.ExamOriginalOwner(ctx, parent.GroupID)
	if err != nil {
		return prepared{}, err
	}
	if !isEditorial(role) && userID != ownerID {
		return prepared{}, ErrForbidden
	}
	latestVersion, err := q.ExamMaxEditVersion(ctx, parent.GroupID)
	if err != nil {
		return prepared{}, err
	}
	latest, err := q.GetLatestExamByGroup(ctx, parent.GroupID)
	if err != nil {
		return prepared{}, err
	}
	res.groupID, res.editVersion, res.baseID = parent.GroupID, latestVersion+1, latest.ID
	return res, nil
}

func (s *Exams) SaveDraft(ctx context.Context, userID int64, submission SubmissionDraft) (UploadResult, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if fields := submission.Validate(); len(fields) != 0 {
		return UploadResult{}, fields
	}
	if _, err := prepare(ctx, s.db, userID, submission); err != nil {
		return UploadResult{}, err
	}
	if submission.SubmissionID != "" {
		current, err := s.Submission(ctx, userID, submission.SubmissionID, false)
		if err != nil {
			return UploadResult{}, err
		}
		if current.Status != Draft || current.RevisionOf != submission.RevisionOf {
			return UploadResult{}, ErrConflict
		}
	}
	var doc []byte
	if len(submission.Documents) > 0 {
		doc = submission.Documents[0]
	}
	var docCount int
	res, err := s.withStagedUpload(ctx, doc, "draft", func(tx *sql.Tx, q *database.Queries, object stagedObject) (UploadResult, error) {
		var result UploadResult
		if submission.SubmissionID != "" {
			var err error
			if submission.SubmissionID, err = resolveStringID(ctx, tx, "submissions", submission.SubmissionID); err != nil {
				return result, err
			}
		}
		if err := q.ExamLockSubmission(ctx, submission.SubmissionID); err != nil {
			return result, err
		}
		metadata, err := prepare(ctx, tx, userID, submission)
		if err != nil {
			return result, err
		}
		subID := submission.SubmissionID
		if subID == "" {
			subID = publicid.New()
			var base *int64
			if metadata.baseID != 0 {
				base = &metadata.baseID
			}
			if err := q.ExamInsertSubmission(ctx, database.ExamInsertSubmissionParams{ID: subID, UserID: userID, RevisionOf: base}); err != nil {
				return result, err
			}
		} else {
			owner, err := q.ExamSubmissionOwner(ctx, subID)
			if err != nil {
				return result, err
			}
			if owner.UserID != userID || Status(owner.Status) != Draft {
				return result, ErrConflict
			}
			if len(doc) != 0 {
				if err := q.ExamDeleteDraftDocuments(ctx, &subID); err != nil {
					return result, err
				}
			}
		}
		placements := submission.placements()
		if len(doc) == 0 {
			if err := q.ExamUpdateDraftDocuments(ctx, database.ExamUpdateDraftDocumentsParams{
				ModuleID: metadata.moduleID, Version: placements[0].Version, ExamDate: submission.Date, Comment: submission.comment(), SubmissionID: &subID,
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
			if err := q.ExamInsertDraftDocument(ctx, database.ExamInsertDraftDocumentParams{
				ID: entryID, GroupID: groupID, UserID: userID, ModuleID: metadata.moduleID, Version: placements[0].Version, ExamDate: submission.Date,
				Comment: submission.comment(), EditVersion: metadata.editVersion, AccessKey: rand.Text(), Nbytes: object.size, Checksum: checksum, SubmissionID: &subID,
			}); err != nil {
				return result, err
			}
			id, err := ensureIntID(ctx, tx, "documents", entryID)
			if err != nil {
				return result, err
			}
			result.IDs = []string{id}
		}
		entries, err := q.ExamSubmissionEntries(ctx, &subID)
		if err != nil {
			return result, err
		}
		docCount = len(entries)
		for _, entryID := range entries {
			if err := writeAssignments(ctx, tx, entryID, placements); err != nil {
				return result, err
			}
		}
		if err := retireObjects(ctx, tx); err != nil {
			return result, err
		}
		pubSubID, err := publicid.Ensure(ctx, tx, "submissions", subID)
		if err != nil {
			return result, err
		}
		result.ModuleID, result.SubmissionID = placements[0].ModuleID, pubSubID
		return result, nil
	})
	if err != nil {
		return UploadResult{}, err
	}
	audit.Audit(ctx, "submission.draft_saved", "success", userID, slog.String("submission_id", res.SubmissionID), slog.Int("documents", docCount))
	return res, nil
}

func Scope(assignments []Assignment) ExamFilter {
	var scope ExamFilter
	for _, a := range assignments {
		scope.Programs = appendUnique(scope.Programs, a.ProgramID)
		scope.Degrees = appendUnique(scope.Degrees, strings.ToLower(a.Degree))
		scope.Versions = appendUnique(scope.Versions, a.Version)
	}
	slices.Sort(scope.Programs)
	slices.Sort(scope.Degrees)
	slices.Sort(scope.Versions)
	return scope
}

func (c Catalog) Assignments(scope ExamFilter) []Assignment {
	scope = c.NormalizeFilter(scope)
	var result []Assignment
	for _, m := range c.modules {
		program, degree := m.Qualification()
		if !c.matchesLegacyProgram(scope, m.ProgramID, degree) {
			continue
		}
		if !slices.Contains(scope.Programs, "all") && !slices.Contains(scope.Programs, m.ProgramID) || !slices.Contains(scope.Degrees, strings.ToLower(degree)) {
			continue
		}
		for _, v := range m.versions {
			if slices.Contains(scope.Versions, v) {
				result = append(result, Assignment{ModuleID: m.ID, ProgramID: m.ProgramID, Version: v, Title: m.Title, Program: program, Degree: degree})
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

func assignments(ctx context.Context, db database.DBTX, entryID int64) ([]Assignment, error) {
	rows, err := database.New(db).ExamAssignments(ctx, entryID)
	if err != nil {
		return nil, err
	}
	result := make([]Assignment, 0, len(rows))
	for _, row := range rows {
		program, degree := splitQualification(row.Program, row.Degree)
		progID, err := studyProgramID(ctx, db, row.ProgramID)
		if err != nil {
			return nil, err
		}
		modID, err := lookupID(ctx, db, "modules", row.ModuleID)
		if err != nil {
			return nil, err
		}
		result = append(result, Assignment{ModuleID: modID, ProgramID: progID, Title: row.Title, Version: row.Version, Program: program, Degree: degree})
	}
	return result, nil
}

func canonicalEntry(ctx context.Context, db database.DBTX, entryID int64) (database.Exam, error) {
	q := database.New(db)
	canonical, err := q.ExamCanonicalEntryID(ctx, entryID)
	if err != nil {
		return database.Exam{}, err
	}
	return q.GetExam(ctx, canonical)
}

func writeAssignments(ctx context.Context, tx *sql.Tx, entryID int64, values []Assignment) error {
	q := database.New(tx)
	if err := q.ExamDeleteAssignments(ctx, entryID); err != nil {
		return err
	}
	for _, a := range values {
		module, err := resolveIntID(ctx, tx, "modules", a.ModuleID)
		if err != nil {
			return err
		}
		if err := q.ExamAddAssignment(ctx, database.ExamAddAssignmentParams{EntryID: entryID, ModuleID: module, Version: a.Version}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Exams) Settings(ctx context.Context, userID int64) (ExamFilter, error) {
	if _, err := accountRole(ctx, s.db, userID); err != nil {
		return ExamFilter{}, err
	}
	prefs, err := s.q.ExamPreferences(ctx, userID)
	if err == nil {
		var f ExamFilter
		for _, field := range []struct {
			raw string
			out *[]string
		}{{prefs.Programs, &f.Programs}, {prefs.Degrees, &f.Degrees}, {prefs.Versions, &f.Versions}} {
			if err := json.Unmarshal([]byte(field.raw), field.out); err != nil {
				return f, err
			}
		}
		return s.publicFilter(ctx, f)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ExamFilter{}, err
	}
	qual, err := s.q.ExamAccountQualification(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ExamFilter{}, nil
	}
	if err != nil {
		return ExamFilter{}, err
	}
	_, degree := splitQualification(qual.Program, qual.Degree)
	id, err := studyProgramID(ctx, s.db, qual.ID)
	if err != nil {
		return ExamFilter{}, err
	}
	res := ExamFilter{Programs: []string{id}}
	if degree != "" {
		res.Degrees = []string{degree}
	}
	return s.publicFilter(ctx, res)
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
	for _, g := range []struct{ values, known []string }{
		{filter.Programs, append(catalog.Programs(), "all")},
		{filter.Degrees, catalog.Degrees()},
		{filter.Versions, catalog.Versions()},
	} {
		if len(g.values) > 100 || slices.ContainsFunc(g.values, func(v string) bool { return !slices.Contains(g.known, v) }) {
			return ValidationErrors{"settings": "Wähle gültige Studiengänge, Abschlüsse und Prüfungsordnungen aus."}
		}
	}
	encode := func(values []string) string {
		unique := slices.Clone(values)
		slices.Sort(unique)
		return filterJSON(slices.Compact(unique))
	}
	return s.q.ExamSavePreferences(ctx, database.ExamSavePreferencesParams{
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

type stagedObject struct {
	checksum, key string
	size          int64
	existing      bool
}

func retireObjects(ctx context.Context, tx *sql.Tx) error {
	q := database.New(tx)
	if err := q.EnqueueRetiredExamBlobJobs(ctx); err != nil {
		return err
	}
	return q.ExamRemoveRetiredBlobs(ctx)
}

func stageObject(ctx context.Context, db database.DBTX, store writableStorage, value []byte, attempts *[]string) (stagedObject, error) {
	checksum := sha256Hex(value)
	stored, err := database.New(db).ExamBlob(ctx, checksum)
	if err == nil {
		if stored.Nbytes != int64(len(value)) {
			return stagedObject{}, fmt.Errorf("%w: Prüfsumme der vorhandenen Datei stimmt nicht überein", ErrStorage)
		}
		if err := verifyStoredObject(ctx, store, stored.BlobKey, checksum, stored.Nbytes); err != nil {
			return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, err)
		}
		return stagedObject{checksum: checksum, key: stored.BlobKey, size: stored.Nbytes, existing: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return stagedObject{}, err
	}
	key := "archive/objects/" + checksum + "/" + rand.Text() + ".pdf"
	*attempts = append(*attempts, key)
	if err := store.Upload(ctx, key, bytes.NewReader(value), int64(len(value)), "application/pdf"); err != nil {
		return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	return stagedObject{checksum: checksum, key: key, size: int64(len(value))}, nil
}

func (o stagedObject) attach(ctx context.Context, tx *sql.Tx) (string, error) {
	q := database.New(tx)
	if o.existing {
		stored, err := q.ExamBlob(ctx, o.checksum)
		if err != nil {
			return "", mapNoRows(err, ErrConflict)
		}
		if stored.BlobKey != o.key || stored.Nbytes != o.size {
			return "", ErrConflict
		}
		return o.checksum, nil
	}
	if err := requireOneRow(q.ExamAttachBlob(ctx, database.ExamAttachBlobParams{Checksum: o.checksum, BlobKey: o.key, Nbytes: o.size})); err != nil {
		return "", mapNoRows(err, ErrConflict)
	}
	return o.checksum, nil
}

func (s *Exams) CleanupBlobs(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	store, ok := s.storage.(writableStorage)
	if !ok {
		return nil
	}
	return runBlobJobs(ctx, s.q, store.Delete)
}

func (s *Exams) CatalogPage(ctx context.Context, f ExamFilter, page, size int) (Catalog, int, error) {
	return s.catalogPage(ctx, f, page, size, "")
}

func (s *Exams) ModulePage(ctx context.Context, id string, f ExamFilter, page, size int) (Module, int, error) {
	c, total, err := s.catalogPage(ctx, f, page, size, id)
	if err != nil {
		return Module{}, 0, err
	}
	if len(c.modules) == 0 {
		return Module{}, total, nil
	}
	mod := c.modules[0]
	for _, m := range c.ExamModules() {
		if m.ID == id || m.Title == mod.Title {
			return m, total, nil
		}
	}
	mod.Exams = nil
	return mod, total, nil
}

func (s *Exams) catalogPage(ctx context.Context, f ExamFilter, page, size int, moduleID string) (Catalog, int, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, 0, err
	}
	defer tx.Rollback()
	q := database.New(tx)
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
		if moduleTitle, err = q.ExamModuleTitle(ctx, internalID); err != nil {
			return result, 0, notFound(err)
		}
		result.modules = append(result.modules, Module{ID: moduleID, Title: moduleTitle})
	}
	ids, err := q.ExamCatalogPrograms(ctx)
	if err != nil {
		return result, 0, err
	}
	for _, id := range ids {
		qual := result.qualifications[id]
		result.programs = appendUnique(result.programs, qual.program)
		result.degrees = appendUnique(result.degrees, qual.degree)
	}
	versions, err := q.ExamCatalogVersions(ctx)
	if err != nil {
		return result, 0, err
	}
	for _, v := range versions {
		result.versions = appendUnique(result.versions, v)
	}
	params := database.ExamCatalogPageParams{
		Page: int64(max(1, page)), PageSize: int64(min(100, max(1, size))),
		ModuleTitle: moduleTitle, Search: normalizeEmail(f.Query),
		ProgramIds: "[]", Degrees: filterJSON(f.Degrees), Versions: filterJSON(f.Versions),
	}
	if moduleID != "" {
		params.ByDocument = 1
	}
	if len(f.Programs) > 0 && !slices.Contains(f.Programs, "all") {
		legacyIDs := result.legacyPrograms(f)
		if len(legacyIDs) == 0 {
			legacyIDs = []string{"-1"}
		}
		params.ProgramIds = filterJSON(legacyIDs)
	}
	rows, err := q.ExamCatalogPage(ctx, params)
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
		program, _ := splitQualification(row.ProgramName, row.ExplicitDegree)
		e := Exam{
			Title: row.Title, Program: program, Version: row.Version, Date: date.Format("2006-01-02"),
			Bytes: row.Nbytes, OwnerID: row.OwnerID, Degree: DegreeLabel(row.Degree), ProgramID: result.qualifications[row.ProgramID].program,
		}
		if row.Comment != nil {
			e.Description = *row.Comment
		}
		if e.ID, err = lookupID(ctx, tx, "documents", row.ID); err != nil {
			return result, 0, err
		}
		if e.ModuleID, err = lookupID(ctx, tx, "modules", row.ModuleID); err != nil {
			return result, 0, err
		}
		e.Assignments = []Assignment{{ModuleID: e.ModuleID, ProgramID: e.ProgramID, Version: e.Version, Title: e.Title, Program: e.Program, Degree: e.Degree}}
		result.exams = append(result.exams, e)
		if !slices.ContainsFunc(result.modules, func(m Module) bool { return m.Title == e.Title }) {
			result.modules = append(result.modules, Module{ID: e.ModuleID, Title: e.Title})
		}
	}
	result.sortFilters()
	return result, total, tx.Commit()
}

func filterJSON(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func (c *Catalog) loadPrograms(ctx context.Context, db database.DBTX) error {
	records, err := database.New(db).ExamQualifications(ctx)
	if err != nil {
		return err
	}
	c.qualifications = make(map[int64]qualification, len(records))
	c.programLabels = make(map[string]string, len(records))
	for _, r := range records {
		legacy, err := lookupID(ctx, db, "programs", r.ID)
		if err != nil {
			return err
		}
		program := legacy
		if r.StudyProgramID != nil {
			if program, err = lookupID(ctx, db, "study_programs", *r.StudyProgramID); err != nil {
				return err
			}
		}
		_, degree := splitQualification(r.Name, r.Degree)
		c.qualifications[r.ID] = qualification{program: program, legacy: legacy, degree: strings.ToLower(degree)}
		c.programLabels[program] = r.Label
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
		inferred = appendUnique(inferred, strings.ToLower(degree))
	}
	f.Programs = programs
	if len(f.Degrees) == 0 && infer {
		f.Degrees = inferred
	}
	f.Degrees = slices.Clone(f.Degrees)
	for i := range f.Degrees {
		f.Degrees[i] = strings.ToLower(f.Degrees[i])
	}
	return f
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
		if q.program == program && q.degree == strings.ToLower(degree) && slices.Contains(f.legacyPrograms, q.legacy) {
			return true
		}
	}
	return false
}

func (s *Exams) SubmissionMailPreference(ctx context.Context, userID int64) (enabled, permitted bool, err error) {
	role, err := accountRole(ctx, s.db, userID)
	if err != nil || !isEditorial(role) {
		return false, false, err
	}
	pref, err := s.q.ExamMailPreference(ctx, userID)
	return pref != 0, true, err
}

func (s *Exams) SaveSubmissionMailPreference(ctx context.Context, userID int64, enabled bool) error {
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if err := requireReviewer(ctx, tx, userID); err != nil {
			return err
		}
		if enabled {
			return q.ExamSubscribeMail(ctx, userID)
		}
		if err := q.ExamUnsubscribeMail(ctx, userID); err != nil {
			return err
		}
		return q.ExamClearUserMail(ctx, userID)
	}); err != nil {
		return err
	}
	audit.Audit(ctx, "submission.mail_preference", "success", userID, slog.Bool("enabled", enabled))
	return nil
}

type submissionMessage struct {
	id, userID             int64
	submissionID, to, name string
	status                 Status
}

func (s *Exams) DeliverSubmissionDecisionMail(ctx context.Context, mailer SubmissionDecisionMailer) error {
	if err := s.q.ExamPruneDecisionMail(ctx); err != nil {
		return err
	}
	rows, err := s.q.ExamDecisionMailBatch(ctx)
	if err != nil {
		return err
	}
	pending := make([]submissionMessage, len(rows))
	for i, r := range rows {
		pending[i] = submissionMessage{id: r.ID, userID: r.UserID, submissionID: r.SubmissionID, to: r.Email, name: r.Name, status: Status(r.Status)}
	}
	return s.deliverMail(ctx, "submission.decision_mail", "submission decision mail", pending, func(m submissionMessage, pubID string) error {
		return mailer.SendSubmissionDecisionEmail(m.to, m.name, pubID, m.status == Approved)
	}, s.q.ExamAckDecisionMail)
}

func (s *Exams) DeliverSubmissionMail(ctx context.Context, mailer SubmissionMailer) error {
	if err := s.q.ExamPruneReviewerMail(ctx); err != nil {
		return err
	}
	rows, err := s.q.ExamReviewerMailBatch(ctx)
	if err != nil {
		return err
	}
	pending := make([]submissionMessage, len(rows))
	for i, r := range rows {
		pending[i] = submissionMessage{id: r.ID, userID: r.UserID, submissionID: r.SubmissionID, to: r.Email, name: r.Name}
	}
	return s.deliverMail(ctx, "submission.mail", "submission mail", pending, func(m submissionMessage, pubID string) error {
		return mailer.SendSubmissionEmail(m.to, m.name, pubID)
	}, s.q.ExamAckReviewerMail)
}

func (s *Exams) deliverMail(ctx context.Context, event, label string, pending []submissionMessage, send func(submissionMessage, string) error, ack func(context.Context, int64) error) error {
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
		if err := ack(ctx, m.id); err != nil {
			return err
		}
		audit.Audit(ctx, event, "smtp_accepted", m.userID, slog.String("submission_id", id))
	}
	return errors.Join(failures...)
}

type Regulation struct {
	ProgramID, Program, Degree, Version string
	Source                              *RegulationSource
}

type RegulationDirectory struct{ records []Regulation }
type RegulationFilter struct{ Query, Program, Degree string }
type RegulationPage struct {
	Records      []Regulation
	Total, Pages int
}

type RegulationDocument struct{ Title, URL, Date string }

type RegulationSource struct {
	Program, Degree, Version                   string
	PO, Handbook                               RegulationDocument
	Amendments, Additional                     []RegulationDocument
	SourceURL, HandbookSourceURL, FrameworkURL string
	Note                                       string
}

func (s RegulationSource) CheckedAt() string { return regulationsChecked }

func (s *RegulationSource) eachDoc(fn func(*RegulationDocument)) {
	fn(&s.PO)
	fn(&s.Handbook)
	for i := range s.Amendments {
		fn(&s.Amendments[i])
	}
	for i := range s.Additional {
		fn(&s.Additional[i])
	}
}

func (s *Exams) Regulations(ctx context.Context) (RegulationDirectory, error) {
	rows, err := s.q.ExamRegulations(ctx)
	if err != nil {
		return RegulationDirectory{}, err
	}
	sources, err := s.storedRegulationSources(ctx)
	if err != nil {
		return RegulationDirectory{}, err
	}
	var result RegulationDirectory
	for _, row := range rows {
		program, degree := splitQualification(row.Program, row.Degree)
		progID, err := lookupID(ctx, s.db, "programs", row.ProgramID)
		if err != nil {
			return RegulationDirectory{}, err
		}
		r := Regulation{ProgramID: progID, Program: program, Degree: degree, Version: row.Version}
		for j := range sources {
			src := &sources[j]
			if (src.Program == r.Program || src.Program == "Internet-Sicherheit" && r.Program == "Internetsicherheit") && src.Degree == r.Degree && src.Version == r.Version {
				r.Source = src
				break
			}
		}
		result.records = append(result.records, r)
	}
	return result, nil
}

func (d RegulationDirectory) Get(program, version string) (Regulation, bool) {
	if i := slices.IndexFunc(d.records, func(r Regulation) bool { return r.ProgramID == program && r.Version == version }); i >= 0 {
		return d.records[i], true
	}
	return Regulation{}, false
}

func (d RegulationDirectory) Programs() []string {
	var values []string
	for _, r := range d.records {
		values = appendUnique(values, r.Program)
	}
	slices.Sort(values)
	return values
}

func (d RegulationDirectory) Filter(f RegulationFilter, number int) (RegulationPage, bool) {
	query := normalizeEmail(f.Query)
	var records []Regulation
	for _, r := range d.records {
		if !strings.Contains(strings.ToLower(r.Program+" "+r.Version), query) ||
			f.Program != "" && f.Program != r.Program || f.Degree != "" && f.Degree != strings.ToLower(r.Degree) {
			continue
		}
		records = append(records, r)
	}
	slice, pages, ok := paginateSlice(records, number, RegulationsPerPage)
	return RegulationPage{Records: slice, Total: len(records), Pages: pages}, ok
}

func (s *Exams) ImportRegulationDocuments(ctx context.Context, directory string) error {
	provider, ok := s.storage.(writableStorage)
	if !ok {
		return ErrStorage
	}
	docs := map[string]bool{}
	for _, src := range regulationSources() {
		src.eachDoc(func(d *RegulationDocument) { docs[d.URL] = true })
	}
	for source := range docs {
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
		checksum := sha256Hex(data)
		snapshot, err := s.q.ExamRegulationSnapshot(ctx, source)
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
		key := "regulations/" + storage.NewObjectToken() + "/" + filename
		if err := provider.Upload(ctx, key, bytes.NewReader(data), int64(len(data)), "application/pdf"); err != nil {
			_ = provider.Delete(ctx, key)
			return err
		}
		if err := s.q.ExamInsertRegulationDocument(ctx, database.ExamInsertRegulationDocumentParams{
			ID: publicid.New(), SourceUrl: source, Filename: filename, BlobKey: key, Sha256: checksum, Nbytes: int64(len(data)),
		}); err != nil {
			return errors.Join(err, provider.Delete(ctx, key))
		}
	}
	return nil
}

func (s *Exams) RegulationDocument(ctx context.Context, id string) (*storage.Object, string, error) {
	doc, err := s.q.ExamRegulationDocument(ctx, id)
	if err != nil {
		return nil, "", err
	}
	obj, err := s.storage.GetObject(ctx, doc.BlobKey)
	return obj, doc.Filename, err
}

func (s *Exams) storedRegulationSources(ctx context.Context) ([]RegulationSource, error) {
	rows, err := s.q.ExamRegulationLinks(ctx)
	if err != nil {
		return nil, err
	}
	links := make(map[string]string, len(rows))
	for _, r := range rows {
		links[r.SourceUrl] = "/admin/regulation-documents/" + r.ID
	}
	sources := regulationSources()
	for i := range sources {
		sources[i].eachDoc(func(d *RegulationDocument) {
			if link := links[d.URL]; link != "" {
				d.URL = link
			}
		})
	}
	return sources, nil
}

func officialNotice(year, filename string) string {
	return whsFiles + "Praesidium/Amtsblatt/Amtliche_Mitteilung_" + year + "/" + filename
}

func regulationSources() []RegulationSource {
	amOct23 := officialNotice("2023", "Amtsblatt_2023_Nr_27_vom_04-10-2023.pdf")
	am2024 := officialNotice("2024", "Amtsblatt_2024_Nr_34_vom_171224.pdf")
	amMar25 := officialNotice("2025", "AM_2025_04_vom_18032025.pdf")
	amJul25 := officialNotice("2025", "AM_2025_35_vom_160725.pdf")
	amFeb26 := officialNotice("2026", "AM_2026_05_vom_24022026.pdf")
	amJun26 := officialNotice("2026", "AM_2026_13_vom_01062026.pdf")
	amJul26 := officialNotice("2026", "AM_2026_17_vom_27072026.pdf")
	amSep26 := officialNotice("2026", "AM_2026_24_vom_16092026.pdf")
	base := whsFiles + "Fachbereich-3/informatik/studiengaenge/"
	var result []RegulationSource
	for _, row := range []struct {
		program, degree, code, handbookDate string
		amendments                          []string
	}{
		{"Informatik", "Bachelor", "IN", "2026-10-09", []string{am2024, amMar25, amJul25, amFeb26, amSep26}},
		{"Wirtschaftsinformatik", "Bachelor", "WI", "2026-10-09", []string{am2024, amMar25, amJul25, amFeb26, amJun26, amJul26, amSep26}},
		{"Informatik", "Master", "IN", "2026-09-22", []string{am2024, amMar25, amJun26, amSep26}},
		{"Internet-Sicherheit", "Master", "IS", "2026-09-22", []string{amOct23, am2024, amMar25, amJul25, amJun26, amSep26}},
		{"Medieninformatik", "Master", "MI", "2026-09-22", []string{amJun26, amSep26}},
		{"Wirtschaftsinformatik", "Master", "WI", "2026-09-22", []string{amMar25, amJun26, amSep26}},
	} {
		prefix, suffix, section, framework := "BPO", "BA", "bachelor", "studium-2023/bachelor-rpo/"
		if row.degree == "Master" {
			prefix, suffix, section, framework = "MPO", "MA", "master", "studium-2023/master/rpo/"
		}
		src := RegulationSource{
			Program: row.program, Degree: row.degree, Version: "2023",
			PO:        RegulationDocument{Title: "Prüfungsordnung", URL: base + "pruefungsordnungen/PO_2023/" + prefix + "_" + row.code + "_2023.pdf", Date: "2023-05-03"},
			Handbook:  RegulationDocument{Title: "Modulhandbuch", URL: base + "modulhandbuecher/PO_2023/MHB_2023_" + row.code + "_" + suffix + ".pdf", Date: row.handbookDate},
			SourceURL: whsInfo + "studium-2023/" + section + "-pos/", HandbookSourceURL: whsInfo + "studium-2023/studienverlauf-" + section + "/", FrameworkURL: whsInfo + framework,
		}
		for _, u := range row.amendments {
			src.Amendments = append(src.Amendments, RegulationDocument{Title: "Änderungssatzung", URL: u})
		}
		result = append(result, src)
	}
	result = append(result, RegulationSource{
		Program: "Informatik und Design", Degree: "Bachelor", Version: "2023",
		PO:         RegulationDocument{Title: "Prüfungsordnung", URL: officialNotice("2025", "AM_2025_17_vom_170625.pdf"), Date: "2025-01-08"},
		Handbook:   RegulationDocument{Title: "Modulhandbuch", URL: base + "modulhandbuecher/PO_2023/MHB_2023_ID_BA.pdf", Date: "2026-09-22"},
		Amendments: []RegulationDocument{{Title: "Änderungssatzung", URL: amJul25}},
		SourceURL:  whsInfo + "studium-2023/bachelor-pos/", HandbookSourceURL: whsInfo + "studium-2023/studienverlauf-bachelor/", FrameworkURL: whsInfo + "studium-2023/bachelor-rpo/",
		Note: "Die WHS führt diesen Studiengang unter PO 2023. Die verlinkte Prüfungsordnung ist vom 08.01.2025; das Modulhandbuch bezeichnet sich weiterhin als PO 2023.",
	})
	legacy := RegulationSource{
		Program: "Medieninformatik", Degree: "Bachelor", Version: "2016",
		PO:        RegulationDocument{Title: "Prüfungsordnung", URL: base + "pruefungsordnungen/PO_2016/BPO_Medieninformatik_2016.pdf"},
		Handbook:  RegulationDocument{Title: "Modulhandbuch", URL: base + "modulhandbuecher/PO_2016/2016_MHB_MI_BA.pdf", Date: "2025-09-17"},
		SourceURL: whsInfo + "studium-2016/bpo/", HandbookSourceURL: whsInfo + "studium-2016/studienverlauf-bachelor/", FrameworkURL: whsInfo + "studium-2023/bachelor-rpo/",
		Note:       "Für Medieninformatik Bachelor veröffentlicht die WHS eine Auslaufordnung. Die darin genannten Fristen sind zu beachten.",
		Additional: []RegulationDocument{{Title: "Auslaufordnung", URL: officialNotice("2025", "AM_2025_10_vom_170425.pdf"), Date: "2025-04-17"}},
	}
	for _, item := range [][2]string{
		{"2018", "AM_2018_Nr.3_vom_07-03-2018.pdf"}, {"2019", "AM_2019_Nr._2_vom_18.01.2019.pdf"},
		{"2019", "AM_Nr._8_vom_22.03.2019.pdf"}, {"2020", "AM_2020_Nr._6_vom_13-03-2020.pdf"},
		{"2020", "Am_2020_Nr-19_vom_14-05-2020.pdf"}, {"2021", "Amtsblatt_2021_Nr._1_vom_21-01-2021.pdf"},
		{"2021", "Amtsblatt_2021_Nr_28_vom_18-08-2021.pdf"}, {"2025", "AM_2025_22_vom_300625.pdf"},
	} {
		legacy.Amendments = append(legacy.Amendments, RegulationDocument{Title: "Änderungssatzung", URL: officialNotice(item[0], item[1])})
	}
	return append(result, legacy)
}

type ModuleFilter struct{ Query, Program, Degree string }
type ModulePage struct {
	Modules      []Module
	Total, Pages int
}

func (c *Catalog) loadModules(ctx context.Context, db database.DBTX, versions map[int64][]string) error {
	records, err := database.New(db).ListExamModules(ctx)
	if err != nil {
		return err
	}
	for _, r := range records {
		id, err := lookupID(ctx, db, "modules", r.ID)
		if err != nil {
			return err
		}
		m := Module{ID: id, ProgramID: c.qualifications[r.ProgramID].program, Title: r.Name, Program: r.ProgramName, StudyProgram: r.StudyProgram, Degree: r.Degree, versions: versions[r.ProgramID]}
		c.modules = append(c.modules, m)
		_, degree := m.Qualification()
		c.programs = appendUnique(c.programs, m.ProgramID)
		c.degrees = appendUnique(c.degrees, strings.ToLower(degree))
	}
	return nil
}

func (c Catalog) ModulePage(filter ModuleFilter, number int) (ModulePage, bool) {
	query := normalizeEmail(filter.Query)
	var records []Module
	for _, m := range c.modules {
		_, degree := m.Qualification()
		if !strings.Contains(strings.ToLower(m.Title), query) ||
			filter.Program != "" && m.ProgramID != filter.Program ||
			filter.Degree != "" && strings.ToLower(degree) != filter.Degree {
			continue
		}
		records = append(records, m)
	}
	slices.SortFunc(records, func(a, b Module) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)),
			strings.Compare(strings.ToLower(a.StudyProgram), strings.ToLower(b.StudyProgram)),
			strings.Compare(strings.ToLower(a.Degree), strings.ToLower(b.Degree)),
			strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID)),
		)
	})
	slice, pages, ok := paginateSlice(records, number, ModulesPerPage)
	return ModulePage{Modules: slice, Total: len(records), Pages: pages}, ok
}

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
	rows, err := s.q.ExamStudyPrograms(ctx)
	if err != nil {
		return StudyProgramDirectory{}, err
	}
	var result StudyProgramDirectory
	indices := map[int64]int{}
	for _, row := range rows {
		idx, ok := indices[row.ID]
		if !ok {
			idx = len(result.programs)
			indices[row.ID] = idx
			result.programs = append(result.programs, StudyProgram{Name: row.Name})
		}
		result.programs[idx].Degrees = appendUnique(result.programs[idx].Degrees, strings.ToLower(row.Degree))
		result.programs[idx].Modules += int(row.ModuleCount)
	}
	return result, nil
}

func (d StudyProgramDirectory) Filter(query, degree string, number int) (StudyProgramPage, bool) {
	query = normalizeEmail(query)
	var records []StudyProgram
	for _, p := range d.programs {
		if strings.Contains(strings.ToLower(p.Name), query) && (degree == "" || slices.Contains(p.Degrees, degree)) {
			records = append(records, p)
		}
	}
	slice, pages, ok := paginateSlice(records, number, StudyProgramsPerPage)
	return StudyProgramPage{Programs: slice, Total: len(records), Pages: pages}, ok
}

func (s *Exams) Revision(ctx context.Context, userID int64, value string) (SubmissionDraft, error) {
	entryID, err := resolveIntID(ctx, s.db, "documents", value)
	if err != nil {
		return SubmissionDraft{}, ErrNotFound
	}
	entry, err := canonicalEntry(ctx, s.db, entryID)
	if err != nil {
		return SubmissionDraft{}, notFound(err)
	}
	latest, err := s.q.GetLatestExamByGroup(ctx, entry.GroupID)
	if err != nil {
		return SubmissionDraft{}, notFound(err)
	}
	moduleID, err := lookupID(ctx, s.db, "modules", latest.ModuleID)
	if err != nil {
		return SubmissionDraft{}, err
	}
	docID, err := lookupID(ctx, s.db, "documents", latest.ID)
	if err != nil {
		return SubmissionDraft{}, err
	}
	sub := SubmissionDraft{ModuleID: moduleID, Version: latest.Version, Date: latest.ExamDate, RevisionOf: docID}
	if sub.Assignments, err = assignments(ctx, s.db, latest.ID); err != nil {
		return SubmissionDraft{}, err
	}
	if latest.Comment != nil {
		sub.Comment = *latest.Comment
	}
	if _, err := prepare(ctx, s.db, userID, sub); err != nil {
		return SubmissionDraft{}, err
	}
	return sub, nil
}

func verifyStoredObject(ctx context.Context, store Storage, key, checksum string, size int64) error {
	obj, err := store.GetObject(ctx, key)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(obj, size+1))
	if err = errors.Join(err, obj.Close()); err != nil {
		return err
	}
	if n != size || hex.EncodeToString(hash.Sum(nil)) != checksum {
		return fmt.Errorf("%w: checksum or size mismatch for %s", ErrStorage, key)
	}
	return nil
}
