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
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

const MaxUploadBytes = 8 << 20

type Status string

const (
	Draft    Status = "draft"
	Pending  Status = "pending"
	Approved Status = "approved"
	Rejected Status = "rejected"
)

type Storage interface {
	GetObject(ctx context.Context, key string) (*storage.Object, error)
}

type writableStorage interface {
	Storage
	Upload(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Delete(ctx context.Context, key string) error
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

func NewExams(db *sql.DB, store Storage) *Exams {
	return &Exams{db: db, q: database.New(db), storage: store}
}

type Exam struct {
	ID, ModuleID, ProgramID, Title, Program, Degree, Version, Date, Description string
	Bytes, OwnerID                                                              int64
	Number                                                                      int
	Assignments                                                                 []Assignment
	programs, degrees, versions                                                 []string
}

type ExamFilter struct {
	Query                       string
	Programs, Degrees, Versions []string
}

type Module struct {
	ID, Title, Program, Degree string
	Exams                      []Exam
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

func (s SubmissionDraft) placement() Assignment {
	if len(s.Assignments) > 0 {
		return s.Assignments[0]
	}
	return Assignment{ModuleID: s.ModuleID, Version: s.Version}
}

type ValidationErrors map[string]string

func (e ValidationErrors) Error() string { return "Prüfe die Angaben im Formular." }

func (s SubmissionDraft) Validate() ValidationErrors {
	res := ValidationErrors{}
	if len(s.Assignments) == 0 && s.ModuleID == "" {
		res["module_id"] = "Wähle ein Modul aus."
	}
	if len(s.Assignments) == 0 && s.Version == "" {
		res["version"] = "Wähle eine Prüfungsordnung aus."
	}
	if d, err := time.Parse("2006-01-02", s.Date); err != nil || d.Year() < 1900 || d.Year() > 2100 {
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

type Catalog struct {
	exams                       []Exam
	programs, versions, degrees []string
	programLabels               map[string]string
	assignments                 []Assignment
}

func (c Catalog) Programs() []string { return slices.Clone(c.programs) }
func (c Catalog) Versions() []string { return slices.Clone(c.versions) }
func (c Catalog) Degrees() []string  { return slices.Clone(c.degrees) }

func (c Catalog) ProgramLabel(id string) string {
	return cmp.Or(c.programLabels[id], id)
}

func (c Catalog) NormalizeFilter(f ExamFilter) ExamFilter {
	var programs []string
	for _, v := range f.Programs {
		programs = appendUnique(programs, v)
	}
	f.Programs, f.Degrees = programs, slices.Clone(f.Degrees)
	for i := range f.Degrees {
		f.Degrees[i] = strings.ToLower(f.Degrees[i])
	}
	return f
}

func (c Catalog) ExamModules() []Module {
	var modules []Module
	indices := map[string]int{}
	for _, exam := range c.exams {
		idx, ok := indices[exam.ModuleID]
		if !ok {
			idx = len(modules)
			indices[exam.ModuleID] = idx
			modules = append(modules, Module{ID: exam.ModuleID, Title: exam.Title})
		}
		if i := slices.IndexFunc(modules[idx].Exams, func(e Exam) bool { return exam.ID != "" && e.ID == exam.ID }); i >= 0 {
			mergeExam(&modules[idx].Exams[i], exam)
		} else {
			modules[idx].Exams = append(modules[idx].Exams, exam)
		}
	}
	return modules
}

func (c Catalog) Assignments(scope ExamFilter) []Assignment {
	var res []Assignment
	for _, a := range c.assignments {
		if (len(scope.Programs) > 0 && !slices.Contains(scope.Programs, a.ProgramID)) ||
			(len(scope.Degrees) > 0 && !slices.Contains(scope.Degrees, strings.ToLower(a.Degree))) ||
			(len(scope.Versions) > 0 && !slices.Contains(scope.Versions, a.Version)) {
			continue
		}
		res = append(res, a)
	}
	return res
}

func (c *Catalog) sortFilters() {
	slices.SortFunc(c.programs, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(c.ProgramLabel(a)), strings.ToLower(c.ProgramLabel(b))), strings.Compare(a, b))
	})
	slices.Sort(c.degrees)
	slices.Sort(c.versions)
	slices.Reverse(c.versions)
}

func DegreeLabel(value string) string {
	switch strings.ToLower(value) {
	case "bachelor":
		return "Bachelor"
	case "master":
		return "Master"
	default:
		return value
	}
}

func Scope(assignments []Assignment) ExamFilter {
	var f ExamFilter
	for _, a := range assignments {
		f.Programs = appendUnique(f.Programs, a.ProgramID)
		f.Degrees = appendUnique(f.Degrees, strings.ToLower(a.Degree))
		f.Versions = appendUnique(f.Versions, a.Version)
	}
	return f
}

func ResolveModules(available []Assignment, titles []string) ([]Assignment, ValidationErrors) {
	if len(titles) == 0 {
		return nil, ValidationErrors{"module_id": "Wähle mindestens ein Modul aus."}
	}
	var res []Assignment
	for _, a := range available {
		if slices.Contains(titles, a.Title) {
			res = append(res, a)
		}
	}
	if len(res) == 0 {
		return nil, ValidationErrors{"module_id": "Wähle mindestens ein passendes Modul aus."}
	}
	return res, nil
}

func appendUnique(values []string, value string) []string {
	if value != "" && !slices.Contains(values, value) {
		return append(values, value)
	}
	return values
}

func mergeExam(target *Exam, value Exam) {
	for _, a := range value.Assignments {
		if !slices.ContainsFunc(target.Assignments, func(x Assignment) bool {
			return x.ModuleID == a.ModuleID && x.ProgramID == a.ProgramID && x.Version == a.Version
		}) {
			target.Assignments = append(target.Assignments, a)
		}
	}
	if target.programs == nil {
		target.programs, target.degrees, target.versions = []string{target.Program}, []string{target.Degree}, []string{target.Version}
	}
	target.programs = appendUnique(target.programs, value.Program)
	target.degrees = appendUnique(target.degrees, value.Degree)
	target.versions = appendUnique(target.versions, value.Version)
	target.Program, target.Degree, target.Version = strings.Join(target.programs, ", "), strings.Join(target.degrees, ", "), strings.Join(target.versions, ", ")
}

func (s *Exams) loadCatalog(ctx context.Context, db database.DBTX) (Catalog, map[string]string, error) {
	q := database.New(db)
	progs, err := q.ListPrograms(ctx)
	if err != nil {
		return Catalog{}, nil, err
	}
	nameToPub, pubToName := make(map[string]string, len(progs)), make(map[string]string, len(progs))
	for _, r := range progs {
		if _, exists := nameToPub[r.Name]; exists {
			continue
		}
		pub, err := lookupID(ctx, db, "programs", r.ID)
		if err != nil {
			return Catalog{}, nil, err
		}
		nameToPub[r.Name], pubToName[pub] = pub, r.Name
	}
	rows, err := q.ExamCatalogOptions(ctx)
	if err != nil {
		return Catalog{}, nil, err
	}
	res := Catalog{programLabels: pubToName}
	for _, r := range rows {
		modPub, err := lookupID(ctx, db, "modules", r.ModuleID)
		if err != nil {
			return Catalog{}, nil, err
		}
		progPub := nameToPub[r.ProgramName]
		res.programs = appendUnique(res.programs, progPub)
		res.degrees = appendUnique(res.degrees, strings.ToLower(r.Degree))
		res.versions = appendUnique(res.versions, r.Year)
		res.assignments = append(res.assignments, Assignment{
			ModuleID: modPub, ProgramID: progPub, Version: r.Year,
			Title: r.ModuleName, Program: r.ProgramName, Degree: r.Degree,
		})
	}
	res.sortFilters()
	return res, nameToPub, nil
}

func (s *Exams) CatalogOptions(ctx context.Context) (Catalog, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, err
	}
	defer tx.Rollback()
	cat, _, err := s.loadCatalog(ctx, tx)
	if err != nil {
		return Catalog{}, err
	}
	return cat, tx.Commit()
}

func (s *Exams) CatalogPage(ctx context.Context, f ExamFilter, page, size int) (Catalog, int, error) {
	return s.catalogPage(ctx, f, page, size, "")
}

func (s *Exams) ModulePage(ctx context.Context, id string, f ExamFilter, page, size int) (Module, int, error) {
	internal, err := resolveIntID(ctx, s.db, "modules", id)
	if err != nil {
		return Module{}, 0, err
	}
	title, err := s.q.ExamModuleTitle(ctx, internal)
	if err != nil {
		return Module{}, 0, notFound(err)
	}
	catalog, total, err := s.catalogPage(ctx, f, page, size, id)
	if err != nil {
		return Module{}, 0, err
	}
	if mods := catalog.ExamModules(); len(mods) > 0 {
		return mods[0], total, nil
	}
	return Module{ID: id, Title: title}, total, nil
}

func (s *Exams) catalogPage(ctx context.Context, f ExamFilter, page, size int, moduleID string) (Catalog, int, error) {
	page, size = max(page, 1), max(size, 1)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Catalog{}, 0, err
	}
	defer tx.Rollback()
	res, nameToPub, err := s.loadCatalog(ctx, tx)
	if err != nil {
		return Catalog{}, 0, err
	}
	f = res.NormalizeFilter(f)
	var modInternal int64
	if moduleID != "" {
		if modInternal, err = resolveIntID(ctx, tx, "modules", moduleID); err != nil {
			return Catalog{}, 0, err
		}
	}
	var programNames []string
	if len(f.Programs) > 0 && !slices.Contains(f.Programs, "all") {
		for _, pub := range f.Programs {
			programNames = appendUnique(programNames, res.programLabels[pub])
		}
		if len(programNames) == 0 {
			programNames = []string{"\x00"}
		}
	}
	params := database.ExamCatalogPageParams{
		ModuleID: modInternal, ProgramNames: filterJSON(programNames),
		Degrees: filterJSON(f.Degrees), Versions: filterJSON(f.Versions),
		Search: strings.ToLower(strings.TrimSpace(f.Query)), Page: int64(page), PageSize: int64(size),
	}
	if moduleID != "" {
		params.ByDocument = 1
	}
	rows, err := database.New(tx).ExamCatalogPage(ctx, params)
	if err != nil {
		return res, 0, err
	}
	total := 0
	for _, row := range rows {
		total = int(row.Total)
		date, err := parseExamDate(row.ExamDate)
		if err != nil {
			return res, 0, fmt.Errorf("exam document %d: %w", row.ID, err)
		}
		docPub, err := lookupID(ctx, tx, "documents", row.ID)
		if err != nil {
			return res, 0, err
		}
		modPub, err := lookupID(ctx, tx, "modules", row.ModuleID)
		if err != nil {
			return res, 0, err
		}
		progPub, degLabel := nameToPub[row.ProgramName], DegreeLabel(row.Degree)
		e := Exam{
			ID: docPub, ModuleID: modPub, ProgramID: progPub, Title: row.Title,
			Program: row.ProgramName, Degree: degLabel, Version: row.Version,
			Date: date.Format("2006-01-02"), Bytes: row.Nbytes, OwnerID: row.OwnerID,
			Assignments: []Assignment{{ModuleID: modPub, ProgramID: progPub, Version: row.Version, Title: row.Title, Program: row.ProgramName, Degree: degLabel}},
		}
		if row.Comment != nil {
			e.Description = *row.Comment
		}
		res.exams = append(res.exams, e)
	}
	return res, total, tx.Commit()
}

func filterJSON(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func parseExamDate(value string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", "02.01.2006"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid exam date %q", value)
}

type bufferedObject struct{ *bytes.Reader }

func (bufferedObject) Close() error { return nil }

func canDownload(status Status, ownerID, userID int64, role string) bool {
	if status == Draft {
		return ownerID == userID
	}
	return status == Approved || isEditorial(role) || ownerID == userID
}

func (s *Exams) Open(ctx context.Context, userID int64, value string) (*storage.Object, error) {
	if s.storage == nil {
		return nil, ErrStorage
	}
	id, err := resolveIntID(ctx, s.db, "documents", value)
	if err != nil {
		return nil, err
	}
	check := func() (database.ExamDownloadRow, error) {
		role, err := accountRole(ctx, s.db, userID)
		if err != nil {
			return database.ExamDownloadRow{}, err
		}
		row, err := s.q.ExamDownload(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			access, err := s.q.ExamDownloadAccess(ctx, id)
			if err != nil {
				return database.ExamDownloadRow{}, notFound(err)
			}
			if !canDownload(Status(access.Status), access.UserID, userID, role) {
				return database.ExamDownloadRow{}, ErrNotFound
			}
			return database.ExamDownloadRow{}, ErrNotFound
		}
		if err != nil {
			return database.ExamDownloadRow{}, err
		}
		if !canDownload(Status(row.Status), row.UserID, userID, role) {
			return database.ExamDownloadRow{}, ErrNotFound
		}
		return row, nil
	}
	row, err := check()
	if err != nil {
		return nil, err
	}
	key := cmp.Or(row.BlobKey, fmt.Sprintf("archive/%d/source.pdf", id))
	obj, err := s.storage.GetObject(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("%w: open exam %d: %w", ErrStorage, id, err)
	}
	data, err := io.ReadAll(io.LimitReader(obj, row.Nbytes+1))
	if err = errors.Join(err, obj.Close()); err != nil {
		return nil, fmt.Errorf("%w: read exam %d: %w", ErrStorage, id, err)
	}
	if int64(len(data)) != row.Nbytes || (row.BlobKey != "" && sha256Hex(data) != row.Checksum) {
		return nil, fmt.Errorf("%w: exam %d failed integrity check", ErrStorage, id)
	}
	recheck, err := check()
	if err != nil {
		return nil, err
	}
	if recheck.BlobKey != row.BlobKey || recheck.Checksum != row.Checksum || recheck.Nbytes != row.Nbytes {
		return nil, ErrConflict
	}
	return &storage.Object{
		ReadCloser: bufferedObject{bytes.NewReader(data)},
		Info:       storage.ObjectInfo{ContentType: "application/pdf", Size: row.Nbytes},
	}, nil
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
	catalog, err := s.CatalogOptions(ctx)
	if err != nil {
		return Submission{}, err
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
		var selected []Assignment
		for _, a := range catalog.assignments {
			if a.ModuleID == modPub && a.Version == row.Version {
				selected = append(selected, a)
			}
		}
		res.ModuleID, res.Title, res.Version, res.Date, res.Comment = modPub, row.Title, row.Version, row.ExamDate, row.Comment
		if len(selected) > 0 {
			res.Program = selected[0].Program
		}
		res.Documents = append(res.Documents, Exam{ID: docPub, ModuleID: modPub, Title: row.Title, Date: row.ExamDate, Bytes: row.Nbytes, Number: i + 1, Assignments: selected})
		if i == 0 {
			res.Assignments = selected
		}
	}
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
	res := make([]Submission, 0, len(rows))
	for _, row := range rows {
		id, err := publicid.Lookup(ctx, s.db, "submissions", row.ID)
		if err != nil {
			return nil, err
		}
		userPub, err := lookupID(ctx, s.db, "users", row.UserID)
		if err != nil {
			return nil, err
		}
		res = append(res, Submission{
			ID: id, UserID: row.UserID, UserPublicID: userPub, Status: Status(row.Status),
			CreatedAt: row.CreatedAt, SubmittedAt: row.SubmittedAt, Name: row.Name,
			Title: row.Title, Count: int(row.DocumentCount), ModuleCount: int(row.ModuleCount),
		})
	}
	return res, nil
}

func (s *Exams) Submit(ctx context.Context, userID int64, value string) error {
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
	audit.Audit(ctx, audit.EventExamSubmitted, audit.OutcomeSuccess, userID, slog.String("submission_id", value))
	return nil
}

func (s *Exams) Review(ctx context.Context, userID int64, value string, approve bool) error {
	return s.review(ctx, userID, value, approve, nil)
}

func (s *Exams) ReviewVersion(ctx context.Context, userID int64, value string, approve bool, expectedToken string) error {
	return s.review(ctx, userID, value, approve, &expectedToken)
}

func (s *Exams) review(ctx context.Context, userID int64, value string, approve bool, expectedToken *string) error {
	value, err := resolveStringID(ctx, s.db, "submissions", value)
	if err != nil {
		return err
	}
	decision := Rejected
	if approve {
		decision = Approved
	}
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if err := q.ExamLockSubmission(ctx, value); err != nil {
			return err
		}
		if err := requireReviewer(ctx, tx, userID); err != nil {
			return err
		}
		if expectedToken != nil {
			if err := checkEditToken(ctx, tx, value, *expectedToken); err != nil {
				return err
			}
		}
		status, err := q.ExamReviewState(ctx, value)
		if err != nil {
			return notFound(err)
		}
		if Status(status) == Draft {
			return ErrNotFound
		}
		entries, err := q.ExamSubmissionEntries(ctx, &value)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return ErrNotFound
		}
		latest := int64(0)
		if approve {
			latest = 1
		}
		for _, id := range entries {
			if err := q.ExamSetEntryLatest(ctx, database.ExamSetEntryLatestParams{IsLatest: latest, ID: id}); err != nil {
				return err
			}
		}
		if err := q.ExamSetDecision(ctx, database.ExamSetDecisionParams{Status: string(decision), UserID: &userID, ID: value}); err != nil {
			return err
		}
		return q.ExamQueueDecisionMail(ctx, database.ExamQueueDecisionMailParams{SubmissionID: value, Status: string(decision)})
	}); err != nil {
		return err
	}
	audit.Audit(ctx, audit.EventExamReviewed, audit.OutcomeSuccess, userID, slog.String("submission_id", value), slog.String("decision", string(decision)))
	return nil
}

func submissionEditToken(ctx context.Context, db database.DBTX, submissionID string) (string, error) {
	rows, err := database.New(db).ExamEditTokenRows(ctx, submissionID)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, r := range rows {
		fmt.Fprintf(h, "%s|%s|%s|%d|%d|%d|%d|%d|%s|%s|%s|%s|%d|%s\n",
			r.Status, r.ReviewedAt, r.ReviewedBy, r.ID, r.GroupID, r.EditVersion, r.IsLatest,
			r.ModuleID, r.Version, r.ExamDate, r.Comment, r.Checksum, r.Nbytes, r.UpdatedAt)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkEditToken(ctx context.Context, db database.DBTX, submissionID, expected string) error {
	current, err := submissionEditToken(ctx, db, submissionID)
	if err != nil || current != expected {
		return cmp.Or(err, ErrConflict)
	}
	return nil
}

type stagedObject struct {
	key, checksum string
	size          int64
	existing      bool
}

func (s *Exams) withStagedUpload(ctx context.Context, doc []byte, commit func(*sql.Tx, *database.Queries, stagedObject) (UploadResult, error)) (result UploadResult, err error) {
	var staged stagedObject
	var uploaded []string
	if len(doc) > 0 {
		store, ok := s.storage.(writableStorage)
		if !ok {
			return UploadResult{}, ErrStorage
		}
		defer func() {
			if err != nil {
				for _, key := range uploaded {
					_ = store.Delete(context.Background(), key)
				}
			}
		}()
		if staged, err = stageObject(ctx, s.db, store, doc, &uploaded); err != nil {
			return UploadResult{}, err
		}
	}
	return withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (UploadResult, error) {
		return commit(tx, q, staged)
	})
}

func stageObject(ctx context.Context, db database.DBTX, store writableStorage, value []byte, uploaded *[]string) (stagedObject, error) {
	sum := sha256Hex(value)
	if existing, err := database.New(db).ExamBlob(ctx, sum); err == nil {
		if existing.Nbytes != int64(len(value)) {
			return stagedObject{}, ErrStorage
		}
		if err := verifyStoredObject(ctx, store, existing.BlobKey, sum, existing.Nbytes); err != nil {
			return stagedObject{}, fmt.Errorf("%w: %w", ErrStorage, err)
		}
		return stagedObject{key: existing.BlobKey, checksum: sum, size: existing.Nbytes, existing: true}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return stagedObject{}, err
	}
	key := "archive/objects/" + sum + "/" + rand.Text() + ".pdf"
	*uploaded = append(*uploaded, key)
	if err := store.Upload(ctx, key, bytes.NewReader(value), int64(len(value)), "application/pdf"); err != nil {
		return stagedObject{}, fmt.Errorf("%w: upload exam blob: %w", ErrStorage, err)
	}
	return stagedObject{key: key, checksum: sum, size: int64(len(value))}, nil
}

func (o stagedObject) attach(ctx context.Context, q *database.Queries) error {
	if o.key == "" {
		return nil
	}
	if o.existing {
		stored, err := q.ExamBlob(ctx, o.checksum)
		if err != nil || stored.BlobKey != o.key || stored.Nbytes != o.size {
			return cmp.Or(mapNoRows(err, ErrConflict), ErrConflict)
		}
		return nil
	}
	return mapNoRows(requireOneRow(q.ExamAttachBlob(ctx, database.ExamAttachBlobParams{Checksum: o.checksum, BlobKey: o.key, Nbytes: o.size})), ErrConflict)
}

func validatePlacement(ctx context.Context, db database.DBTX, q *database.Queries, p Assignment) (int64, error) {
	modID, err := resolveIntID(ctx, db, "modules", p.ModuleID)
	if err != nil {
		return 0, ValidationErrors{"module_id": "Wähle ein gültiges Modul aus."}
	}
	if _, err := q.ExamCheckPlacement(ctx, database.ExamCheckPlacementParams{ModuleID: modID, Version: p.Version}); err != nil {
		return 0, ValidationErrors{"module_id": "Modul und Prüfungsordnung passen nicht zusammen."}
	}
	return modID, nil
}

func (s *Exams) SaveDraft(ctx context.Context, userID int64, sub SubmissionDraft) (UploadResult, error) {
	return s.saveSubmission(ctx, userID, sub, false, "")
}

func (s *Exams) EditSubmission(ctx context.Context, userID int64, sub SubmissionDraft, expected string) (UploadResult, error) {
	return s.saveSubmission(ctx, userID, sub, true, expected)
}

func (s *Exams) checkSubmissionAuth(ctx context.Context, db database.DBTX, q *database.Queries, userID int64, sub SubmissionDraft, reviewer bool) (string, error) {
	if reviewer {
		if err := requireReviewer(ctx, db, userID); err != nil {
			return "", err
		}
		subID, err := resolveStringID(ctx, db, "submissions", sub.SubmissionID)
		if err != nil {
			return "", err
		}
		status, err := q.ExamSubmissionStatus(ctx, subID)
		if err != nil {
			return "", notFound(err)
		}
		if Status(status) == Draft {
			return "", ErrNotFound
		}
		return subID, nil
	}
	if _, err := accountRole(ctx, db, userID); err != nil {
		return "", err
	}
	if sub.SubmissionID == "" {
		return "", nil
	}
	subID, err := resolveStringID(ctx, db, "submissions", sub.SubmissionID)
	if err != nil {
		return "", err
	}
	owner, err := q.ExamSubmissionOwner(ctx, subID)
	if err != nil {
		return "", notFound(err)
	}
	if owner.UserID != userID {
		return "", ErrNotFound
	}
	if Status(owner.Status) != Draft {
		return "", ErrConflict
	}
	return subID, nil
}

func (s *Exams) saveSubmission(ctx context.Context, userID int64, sub SubmissionDraft, reviewer bool, expected string) (UploadResult, error) {
	if errs := sub.Validate(); len(errs) > 0 {
		return UploadResult{}, errs
	}
	if _, err := s.checkSubmissionAuth(ctx, s.db, s.q, userID, sub, reviewer); err != nil {
		return UploadResult{}, err
	}
	p := sub.placement()
	if _, err := validatePlacement(ctx, s.db, s.q, p); err != nil {
		return UploadResult{}, err
	}
	var doc []byte
	if len(sub.Documents) > 0 {
		doc = sub.Documents[0]
	}
	res, err := s.withStagedUpload(ctx, doc, func(tx *sql.Tx, q *database.Queries, staged stagedObject) (UploadResult, error) {
		if err := staged.attach(ctx, q); err != nil {
			return UploadResult{}, err
		}
		subID, err := s.checkSubmissionAuth(ctx, tx, q, userID, sub, reviewer)
		if err != nil {
			return UploadResult{}, err
		}
		if reviewer {
			if err := q.ExamLockSubmission(ctx, subID); err != nil {
				return UploadResult{}, err
			}
			if err := checkEditToken(ctx, tx, subID, expected); err != nil {
				return UploadResult{}, err
			}
		} else if subID == "" {
			subID = randomHex(16)
			if err := q.ExamInsertSubmission(ctx, database.ExamInsertSubmissionParams{ID: subID, UserID: userID}); err != nil {
				return UploadResult{}, err
			}
			if _, err := publicid.Ensure(ctx, tx, "submissions", subID); err != nil {
				return UploadResult{}, err
			}
		}
		modID, err := validatePlacement(ctx, tx, q, p)
		if err != nil {
			return UploadResult{}, err
		}
		var docIDs []string
		if !reviewer && len(doc) > 0 {
			if err := q.ExamDeleteDraftDocuments(ctx, &subID); err != nil {
				return UploadResult{}, err
			}
			nextID, err := publicid.NextInteger(ctx, tx, "documents")
			if err != nil {
				return UploadResult{}, err
			}
			if err := q.ExamInsertDraftDocument(ctx, database.ExamInsertDraftDocumentParams{
				ID: nextID, GroupID: nextID, UserID: userID, ModuleID: modID, Version: p.Version,
				ExamDate: sub.Date, Comment: sub.comment(), EditVersion: 1,
				AccessKey: randomHex(16), Nbytes: staged.size, Checksum: staged.checksum, SubmissionID: &subID,
			}); err != nil {
				return UploadResult{}, err
			}
			pubDoc, err := ensureIntID(ctx, tx, "documents", nextID)
			if err != nil {
				return UploadResult{}, err
			}
			docIDs = []string{pubDoc}
		} else {
			entries, err := q.ExamSubmissionEntries(ctx, &subID)
			if err != nil {
				return UploadResult{}, err
			}
			if len(entries) == 0 {
				return UploadResult{}, ErrNotFound
			}
			for _, id := range entries {
				if len(doc) > 0 {
					if err := q.ExamReplaceEntryPDF(ctx, database.ExamReplaceEntryPDFParams{Checksum: staged.checksum, Nbytes: staged.size, ID: id}); err != nil {
						return UploadResult{}, err
					}
				}
				if err := q.ExamUpdateEntry(ctx, database.ExamUpdateEntryParams{
					ModuleID: modID, Version: p.Version, ExamDate: sub.Date, Comment: sub.comment(), ID: id,
				}); err != nil {
					return UploadResult{}, err
				}
				pub, err := lookupID(ctx, tx, "documents", id)
				if err != nil {
					return UploadResult{}, err
				}
				docIDs = append(docIDs, pub)
			}
		}
		if err := q.EnqueueRetiredExamBlobJobs(ctx); err != nil {
			return UploadResult{}, err
		}
		if err := q.ExamRemoveRetiredBlobs(ctx); err != nil {
			return UploadResult{}, err
		}
		pubSub, err := publicid.Lookup(ctx, tx, "submissions", subID)
		if err != nil {
			return UploadResult{}, err
		}
		return UploadResult{ModuleID: p.ModuleID, SubmissionID: pubSub, IDs: docIDs}, nil
	})
	if err == nil {
		event := audit.EventExamDraftSaved
		if reviewer {
			event = audit.EventExamSubmissionEdited
		}
		audit.Audit(ctx, event, audit.OutcomeSuccess, userID, slog.String("submission_id", res.SubmissionID))
	}
	return res, err
}

func (s *Exams) Settings(ctx context.Context, userID int64) (ExamFilter, error) {
	if _, err := accountRole(ctx, s.db, userID); err != nil {
		return ExamFilter{}, err
	}
	row, err := s.q.ExamPreferences(ctx, userID)
	if err == nil {
		var f ExamFilter
		_ = json.Unmarshal([]byte(row.Programs), &f.Programs)
		_ = json.Unmarshal([]byte(row.Degrees), &f.Degrees)
		_ = json.Unmarshal([]byte(row.Versions), &f.Versions)
		return f, nil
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
	_, nameToPub, err := s.loadCatalog(ctx, s.db)
	if err != nil {
		return ExamFilter{}, err
	}
	var f ExamFilter
	if pub := nameToPub[qual.Program]; pub != "" {
		f.Programs = []string{pub}
	}
	if qual.Degree != "" {
		f.Degrees = []string{strings.ToLower(qual.Degree)}
	}
	return f, nil
}

func (s *Exams) SaveSettings(ctx context.Context, userID int64, filter ExamFilter) error {
	catalog, err := s.CatalogOptions(ctx)
	if err != nil {
		return err
	}
	filter = catalog.NormalizeFilter(filter)
	errs := ValidationErrors{}
	for _, check := range []struct {
		field         string
		values, known []string
		msg           string
	}{
		{"program", filter.Programs, catalog.programs, "Wähle gültige Studiengänge aus."},
		{"degree", filter.Degrees, catalog.degrees, "Wähle gültige Abschlüsse aus."},
		{"version", filter.Versions, catalog.versions, "Wähle gültige Prüfungsordnungen aus."},
	} {
		for _, v := range check.values {
			if !slices.Contains(check.known, v) {
				errs[check.field] = check.msg
			}
		}
	}
	if len(errs) > 0 {
		return errs
	}
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if _, err := accountRole(ctx, tx, userID); err != nil {
			return err
		}
		return q.ExamSavePreferences(ctx, database.ExamSavePreferencesParams{
			UserID: userID, Programs: filterJSON(filter.Programs), Degrees: filterJSON(filter.Degrees), Versions: filterJSON(filter.Versions),
		})
	}); err != nil {
		return err
	}
	audit.Audit(ctx, audit.EventExamSettingsSaved, audit.OutcomeSuccess, userID, slog.String("setting", "filter"))
	return nil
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
	audit.Audit(ctx, audit.EventExamSettingsSaved, audit.OutcomeSuccess, userID, slog.String("setting", "mail_notifications"), slog.Bool("enabled", enabled))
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
			audit.Log(ctx, event, "smtp_failed", m.userID, slog.String("submission_id", id))
			failures = append(failures, fmt.Errorf("deliver %s: %w", label, err))
			continue
		}
		if err := ack(ctx, m.id); err != nil {
			return err
		}
		audit.Log(ctx, event, "smtp_accepted", m.userID, slog.String("submission_id", id))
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

func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
