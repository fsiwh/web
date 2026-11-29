package exams

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
)

type Status string

const (
	Draft    Status = "draft"
	Pending  Status = "pending"
	Approved Status = "approved"
	Rejected Status = "rejected"
)

var ErrConflict = errors.New("Die Einreichung wurde bereits geändert. Lade die Seite neu und prüfe den aktuellen Stand.")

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

func (s *Service) Submission(ctx context.Context, userID int64, value string, reviewer bool) (Submission, error) {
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

func (s *Service) Submissions(ctx context.Context, userID int64, reviewer bool) ([]Submission, error) {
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

func (s *Service) Submit(ctx context.Context, userID int64, value string) error {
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

func (s *Service) Review(ctx context.Context, userID int64, value string, approve bool) error {
	return s.review(ctx, userID, value, approve, nil)
}

func (s *Service) ReviewVersion(ctx context.Context, userID int64, value string, approve bool, expectedToken string) error {
	return s.review(ctx, userID, value, approve, &expectedToken)
}

func (s *Service) review(ctx context.Context, userID int64, value string, approve bool, expectedToken *string) error {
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
				moduleID, err := resolveID(ctx, tx, "modules", a.ModuleID)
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

func (s *Service) EditSubmission(ctx context.Context, userID int64, submission SubmissionDraft, expected string) (result UploadResult, err error) {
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
