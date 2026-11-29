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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

const MaxUploadBytes = 32 << 20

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

type ExamFilter struct {
	Query                       string
	Programs, Versions, Degrees []string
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
	ID, Name, Title, Program, ModuleID, Version, Date, Comment string
	UserID                                                     int64
	UserPublicID, CreatedAt, EditToken                         string
	Status                                                     Status
	SubmittedAt, ReviewedAt                                    *string
	Documents                                                  []Exam
	Count, ModuleCount                                         int
	Assignments                                                []Assignment
	SharedAssignments                                          bool
}

type SubmissionDraft struct {
	ModuleID, Version, Date, Comment string
	SubmissionID                     string `json:"RequestID"`
	Documents                        [][]byte
	Assignments                      []Assignment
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
	return res
}

type UploadResult struct {
	ModuleID     string
	SubmissionID string `json:"RequestID"`
	IDs          []string
}

type qualification struct{ program, degree string }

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

func (c Catalog) sortFilters() {
	slices.SortFunc(c.programs, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(c.ProgramLabel(a)), strings.ToLower(c.ProgramLabel(b))), strings.Compare(a, b))
	})
	slices.Sort(c.degrees)
	slices.Sort(c.versions)
	slices.Reverse(c.versions)
}

func (s *Exams) CatalogOptions(ctx context.Context) (Catalog, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, err
	}
	defer tx.Rollback()
	q := database.New(tx)
	result := Catalog{modules: []Module{}}
	if err := result.loadPrograms(ctx, tx); err != nil {
		return Catalog{}, err
	}
	versions, err := q.ListProgramVersions(ctx)
	if err != nil {
		return Catalog{}, err
	}
	qualVersions := map[int64][]string{}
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
	records, err := q.ListExamModules(ctx)
	if err != nil {
		return Catalog{}, err
	}
	for _, r := range records {
		id, err := lookupID(ctx, tx, "modules", r.ID)
		if err != nil {
			return Catalog{}, err
		}
		m := Module{ID: id, ProgramID: result.qualifications[r.ProgramID].program, Title: r.Name, Program: r.ProgramName, StudyProgram: r.StudyProgram, Degree: r.Degree, versions: qualVersions[r.ProgramID]}
		result.modules = append(result.modules, m)
		_, degree := m.Qualification()
		result.programs = appendUnique(result.programs, m.ProgramID)
		result.degrees = appendUnique(result.degrees, strings.ToLower(degree))
	}
	result.sortFilters()
	return result, tx.Commit()
}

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
		rawStatus, err := q.ExamReviewState(ctx, value)
		if err != nil {
			return notFound(err)
		}
		if expectedToken != nil {
			if err := checkEditToken(ctx, tx, value, *expectedToken); err != nil {
				return err
			}
		}
		prevStatus = Status(rawStatus)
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
		for _, id := range ids {
			if approve {
				entry, err := q.GetExam(ctx, id)
				if err != nil {
					return err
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
				if err := q.ExamSetEntryLatest(ctx, database.ExamSetEntryLatestParams{ID: id, IsLatest: 1}); err != nil {
					return err
				}
			} else if prevStatus == Approved {
				if err := q.ExamSetEntryLatest(ctx, database.ExamSetEntryLatestParams{ID: id, IsLatest: 0}); err != nil {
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
		moduleID, err := prepare(ctx, tx, userID, submission)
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
			ModuleID: moduleID, Version: placements[0].Version, ExamDate: submission.Date, Comment: submission.comment(), ID: entryID,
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

func prepare(ctx context.Context, db database.DBTX, userID int64, submission SubmissionDraft) (int64, error) {
	if _, err := accountRole(ctx, db, userID); err != nil {
		return 0, err
	}
	q := database.New(db)
	var firstModuleID int64
	for i, a := range submission.placements() {
		moduleID, err := resolveIntID(ctx, db, "modules", a.ModuleID)
		if err != nil {
			return 0, ValidationErrors{"module_id": "Wähle ein gültiges Modul aus."}
		}
		if _, err := q.ExamCheckPlacement(ctx, database.ExamCheckPlacementParams{ModuleID: moduleID, Version: a.Version}); errors.Is(err, sql.ErrNoRows) {
			return 0, ValidationErrors{"module_id": "Wähle gültige Module und dazugehörige Prüfungsordnungen aus."}
		} else if err != nil {
			return 0, err
		}
		if i == 0 {
			firstModuleID = moduleID
		}
	}
	return firstModuleID, nil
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
		if current.Status != Draft {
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
		moduleID, err := prepare(ctx, tx, userID, submission)
		if err != nil {
			return result, err
		}
		subID := submission.SubmissionID
		if subID == "" {
			subID = publicid.New()
			if err := q.ExamInsertSubmission(ctx, database.ExamInsertSubmissionParams{ID: subID, UserID: userID}); err != nil {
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
				ModuleID: moduleID, Version: placements[0].Version, ExamDate: submission.Date, Comment: submission.comment(), SubmissionID: &subID,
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
			if err := q.ExamInsertDraftDocument(ctx, database.ExamInsertDraftDocumentParams{
				ID: entryID, GroupID: entryID, UserID: userID, ModuleID: moduleID, Version: placements[0].Version, ExamDate: submission.Date,
				Comment: submission.comment(), EditVersion: 1, AccessKey: rand.Text(), Nbytes: object.size, Checksum: checksum, SubmissionID: &subID,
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
		var programIDs []string
		for id, qual := range result.qualifications {
			if slices.Contains(f.Programs, qual.program) {
				programIDs = append(programIDs, strconv.FormatInt(id, 10))
			}
		}
		if len(programIDs) == 0 {
			programIDs = []string{"-1"}
		}
		params.ProgramIds = filterJSON(programIDs)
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
		program, err := lookupID(ctx, db, "programs", r.ID)
		if err != nil {
			return err
		}
		if r.StudyProgramID != nil {
			if program, err = lookupID(ctx, db, "study_programs", *r.StudyProgramID); err != nil {
				return err
			}
		}
		_, degree := splitQualification(r.Name, r.Degree)
		c.qualifications[r.ID] = qualification{program: program, degree: strings.ToLower(degree)}
		c.programLabels[program] = r.Label
	}
	return nil
}

func (c Catalog) NormalizeFilter(f ExamFilter) ExamFilter {
	var programs []string
	for _, value := range f.Programs {
		programs = appendUnique(programs, value)
	}
	f.Programs = programs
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
