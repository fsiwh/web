-- +goose Up

CREATE TABLE audit_new (
    id            INTEGER PRIMARY KEY,
    occurred_at   TEXT    NOT NULL,
    event         TEXT    NOT NULL,
    category      TEXT    NOT NULL CHECK (category IN ('account', 'access', 'content', 'exams')),
    outcome       TEXT    NOT NULL CHECK (outcome IN ('success', 'denied', 'failure', 'pending')),
    actor_user_id INTEGER,
    user_id       INTEGER,
    request_id    TEXT    NOT NULL DEFAULT '',
    method        TEXT    NOT NULL DEFAULT '',
    route         TEXT    NOT NULL DEFAULT '',
    details       TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(details))
) STRICT;

INSERT INTO audit_new (id, occurred_at, event, category, outcome, actor_user_id, user_id, request_id, method, route, details)
SELECT
    id,
    occurred_at,
    CASE event
        WHEN 'submission.submitted' THEN 'exam.submitted'
        WHEN 'submission.reviewed' THEN 'exam.reviewed'
        WHEN 'submission.edited' THEN 'exam.submission_edited'
        WHEN 'submission.draft_saved' THEN 'exam.draft_saved'
        WHEN 'submission.mail_preference' THEN 'exam.settings_saved'
        WHEN 'exam_document.access' THEN 'exam.document_accessed'
        WHEN 'exam.program_saved' THEN 'exam.curriculum_saved'
        WHEN 'exam.regulation_saved' THEN 'exam.curriculum_saved'
        WHEN 'exam.module_saved' THEN 'exam.curriculum_saved'
        WHEN 'exam.program_deleted' THEN 'exam.curriculum_deleted'
        WHEN 'exam.regulation_deleted' THEN 'exam.curriculum_deleted'
        WHEN 'exam.module_deleted' THEN 'exam.curriculum_deleted'
        WHEN 'account.email_confirmed' THEN 'account.verification'
        WHEN 'account.confirmation_resent' THEN 'account.verification'
        WHEN 'account.token' THEN 'account.verification'
        WHEN 'account.password_reset_requested' THEN 'account.password_reset'
        WHEN 'account.email_changed' THEN 'account.updated'
        WHEN 'account.name_changed' THEN 'account.updated'
        WHEN 'account.preferences' THEN 'account.updated'
        WHEN 'account.email_change_requested' THEN 'account.updated'
        WHEN 'account.password_changed' THEN 'account.updated'
        WHEN 'request.csrf' THEN 'access.denied'
        ELSE event
    END AS event,
    CASE
        WHEN event LIKE 'content.%' THEN 'content'
        WHEN event LIKE 'exam.%' OR event LIKE 'submission.%' OR event = 'exam_document.access' THEN 'exams'
        WHEN event LIKE 'access.%' OR event LIKE 'session.%' OR event = 'request.csrf' THEN 'access'
        ELSE 'account'
    END AS category,
    CASE
        WHEN outcome IN ('success', 'granted', 'approved', 'password_reset', 'invitation_accepted', 'account_access_revoked', 'password_changed_other_sessions') THEN 'success'
        WHEN event IN ('submission.reviewed', 'exam.reviewed') AND outcome = 'rejected' THEN 'success'
        WHEN outcome IN ('mail_queued', 'verification_queued', 'pending') THEN 'pending'
        WHEN outcome IN ('denied', 'rejected', 'login_required', 'insufficient_role') OR event IN ('access.denied', 'request.csrf') THEN 'denied'
        ELSE 'failure'
    END AS outcome,
    actor_user_id,
    user_id,
    request_id,
    method,
    route,
    CASE
        WHEN event = 'request.csrf' THEN json_set(details, '$.reason', 'csrf_rejected')
        WHEN event IN ('submission.reviewed', 'exam.reviewed') AND outcome IN ('approved', 'rejected') THEN json_set(details, '$.decision', outcome)
        WHEN outcome NOT IN ('success', 'denied', 'failure', 'pending', 'granted') THEN json_set(details, '$.reason', outcome)
        ELSE details
    END AS details
FROM audit
WHERE event NOT IN (
    'http.request',
    'session.created',
    'session.expired',
    'account.tokens_expired',
    'account.mail',
    'submission.mail',
    'submission.decision_mail'
);

DROP TABLE audit;
ALTER TABLE audit_new RENAME TO audit;

CREATE INDEX idx_audit_occurred_at ON audit (occurred_at DESC, id DESC);
CREATE INDEX idx_audit_category_outcome ON audit (category, outcome);

-- +goose Down
SELECT 1;
