package exams

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/model/meetings"
)

const MaxUploadBytes = 32 << 20

var ErrForbidden = errors.New("Du hast keine Berechtigung, diese Altklausur zu ändern.")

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
		if message := meetings.PDFError(document); message != "" {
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
		moduleID, err := resolveID(ctx, db, "modules", a.ModuleID)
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
	parentID, err := resolveID(ctx, db, "documents", submission.RevisionOf)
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

func (s *Service) SaveDraft(ctx context.Context, userID int64, submission SubmissionDraft) (result UploadResult, err error) {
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
