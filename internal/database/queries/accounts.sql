-- name: GetAccountLoginRole :one
SELECT role FROM users WHERE id = sqlc.arg(user_id) AND deleted_at IS NULL;

-- name: CreateWebSession :exec
INSERT INTO web_sessions (id, user_id, expires_at, idle_expires_at, remembered, login_role)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GetWebSession :one
SELECT ws.user_id, ws.expires_at, ws.idle_expires_at, ws.remembered, ws.login_role,
       COALESCE(u.role, '') AS role, COALESCE(u.active, 0) AS active,
       COALESCE(u.verified, 0) AS verified
FROM web_sessions ws
LEFT JOIN users u ON u.id = ws.user_id AND u.deleted_at IS NULL
WHERE ws.id = sqlc.arg(id);

-- name: TouchWebSession :execrows
UPDATE web_sessions SET idle_expires_at = sqlc.narg(idle_expires_at)
WHERE id = sqlc.arg(id) AND expires_at > sqlc.arg(now) AND idle_expires_at > sqlc.arg(now);

-- name: DeleteWebSession :exec
DELETE FROM web_sessions WHERE id = ?;

-- name: DeleteUserWebSessions :exec
DELETE FROM web_sessions WHERE user_id = sqlc.arg(user_id);

-- name: DeleteOtherUserWebSessions :exec
DELETE FROM web_sessions WHERE user_id = sqlc.arg(user_id) AND id <> sqlc.arg(session_id);

-- name: PurgeExpiredWebSessions :many
DELETE FROM web_sessions WHERE expires_at <= sqlc.arg(now) OR idle_expires_at <= sqlc.arg(now)
RETURNING user_id;

-- name: ListAccountDirectory :many
SELECT u.id, u.name, lower(u.email) AS email, u.role, COALESCE(p.name, '') AS program,
       COALESCE(pq.degree, '') AS degree, u.active, u.verified, u.invitation_pending
FROM users u
LEFT JOIN programs p ON p.id = u.program_id
LEFT JOIN program_qualifications pq ON pq.legacy_program_id = p.id
WHERE u.deleted_at IS NULL
ORDER BY u.name COLLATE NOCASE, u.id;

-- name: GetAccountPublicProfile :one
SELECT id, name FROM users WHERE id = ? AND private = 0 AND deleted_at IS NULL;

-- name: ListAccountStudyPrograms :many
SELECT DISTINCT pub.public_id, sp.name
FROM study_programs sp
JOIN program_qualifications pq ON pq.study_program_id = sp.id
JOIN programs p ON p.id = pq.legacy_program_id AND p.deleted_at IS NULL
JOIN public_ids pub ON pub.namespace = 'study_programs' AND pub.record_id = CAST(sp.id AS TEXT) AND pub.retired = 0
ORDER BY sp.name COLLATE NOCASE, sp.id;

-- name: GetAccountQualification :one
SELECT p.id FROM public_ids pub
JOIN program_qualifications pq ON CAST(pq.study_program_id AS TEXT) = pub.record_id
JOIN programs p ON p.id = pq.legacy_program_id AND p.deleted_at IS NULL
WHERE pub.namespace = 'study_programs' AND pub.public_id = sqlc.arg(public_id) AND pub.retired = 0
  AND lower(pq.degree) = sqlc.arg(degree)
ORDER BY p.id LIMIT 1;

-- name: ListAccountProgramVersions :many
SELECT DISTINCT pv.name FROM program_versions pv
JOIN programs p ON p.id = pv.program_id AND p.deleted_at IS NULL
JOIN program_qualifications pq ON pq.legacy_program_id = p.id
ORDER BY pv.name DESC;

-- name: HasAccountProgramVersion :one
SELECT EXISTS(SELECT 1 FROM program_versions WHERE program_id = sqlc.arg(program_id) AND name = sqlc.arg(name));

-- name: AccountEmailInUse :one
SELECT EXISTS(SELECT 1 FROM users WHERE lower(email) = lower(sqlc.arg(email)));

-- name: OtherAccountEmailInUse :one
SELECT EXISTS(SELECT 1 FROM users WHERE lower(email) = lower(sqlc.arg(email)) AND id <> sqlc.arg(user_id));

-- name: InsertAccountArchivePreferences :exec
INSERT INTO user_archive_preferences (user_id, programs, degrees, versions) VALUES (?, ?, ?, ?);

-- name: UpsertAccountToken :exec
INSERT INTO user_tokens (id, user_id, kind, expires_at) VALUES (?, ?, ?, ?)
ON CONFLICT(user_id, kind) DO UPDATE SET id = excluded.id, expires_at = excluded.expires_at;

-- name: DeleteAccountTokens :exec
DELETE FROM user_tokens WHERE user_id = ?;

-- name: PurgeExpiredAccountTokens :execresult
DELETE FROM user_tokens WHERE expires_at <= ?;

-- name: LockAccountTokenForWrite :exec
UPDATE user_tokens SET id = id WHERE id = sqlc.arg(id);

-- name: HasAccountResetToken :one
SELECT EXISTS(SELECT 1 FROM user_tokens t JOIN users u ON u.id = t.user_id
  WHERE t.id = sqlc.arg(id) AND t.kind = 'reset' AND t.expires_at > sqlc.arg(now) AND u.deleted_at IS NULL);

-- name: ConsumeAccountToken :one
DELETE FROM user_tokens WHERE user_tokens.id = sqlc.arg(id) AND kind = sqlc.arg(kind) AND expires_at > sqlc.arg(now)
  AND user_id IN (SELECT users.id FROM users WHERE deleted_at IS NULL AND (sqlc.arg(kind) <> 'verify' OR invitation_pending = 0))
RETURNING user_id;

-- name: SetAccountInvitationPending :exec
UPDATE users SET invitation_pending = sqlc.arg(pending) WHERE id = sqlc.arg(user_id);

-- name: GetAccountInvitation :one
SELECT u.name, u.email FROM user_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.id = sqlc.arg(id) AND t.kind = 'verify' AND t.expires_at > sqlc.arg(now)
  AND u.invitation_pending = 1 AND u.verified = 0 AND u.active = 1 AND u.deleted_at IS NULL;

-- name: ConsumeAccountInvitation :one
DELETE FROM user_tokens WHERE user_tokens.id = sqlc.arg(id) AND kind = 'verify' AND expires_at > sqlc.arg(now)
  AND user_id IN (SELECT users.id FROM users WHERE invitation_pending = 1 AND verified = 0 AND active = 1 AND deleted_at IS NULL)
RETURNING user_id;

-- name: GetAccountPreferences :one
SELECT u.name, lower(u.email) AS email, COALESCE(c.email, '') AS pending_email
FROM users u LEFT JOIN account_email_changes c ON c.user_id = u.id
  AND lower(c.previous_email) = lower(u.email)
  AND EXISTS(SELECT 1 FROM user_tokens t WHERE t.id = c.token_id AND t.expires_at > sqlc.arg(now))
WHERE u.id = sqlc.arg(user_id) AND u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL;

-- name: UpdateAccountName :execrows
UPDATE users SET name = sqlc.arg(name), updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')
WHERE id = sqlc.arg(user_id) AND active = 1 AND verified = 1 AND deleted_at IS NULL;

-- name: GetAccountPreferenceCredential :one
SELECT password FROM users WHERE id = ? AND active = 1 AND verified = 1 AND deleted_at IS NULL;

-- name: GetAccountIdentityWithCredential :one
SELECT email, name FROM users WHERE id = sqlc.arg(user_id) AND password = sqlc.arg(password)
  AND active = 1 AND verified = 1 AND deleted_at IS NULL;

-- name: UpdateAccountPasswordWithCredential :execrows
UPDATE users SET password = sqlc.arg(password), password_reset_token = NULL, password_reset_expires = NULL,
  updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')
WHERE id = sqlc.arg(user_id) AND password = sqlc.arg(previous_password)
  AND active = 1 AND verified = 1 AND deleted_at IS NULL;

-- name: DeletePendingAccountEmailChange :exec
DELETE FROM account_email_changes WHERE user_id = ?;

-- name: InsertPendingAccountEmailChange :exec
INSERT INTO account_email_changes (user_id, token_id, email, previous_email)
SELECT user_tokens.user_id, user_tokens.id, sqlc.arg(email), sqlc.arg(previous_email) FROM user_tokens
WHERE user_tokens.user_id = sqlc.arg(user_id) AND user_tokens.kind = 'verify';

-- name: GetPendingAccountEmailChange :one
SELECT c.email, c.previous_email FROM account_email_changes c
JOIN users u ON u.id = c.user_id
WHERE c.token_id = sqlc.arg(token_id) AND u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL
  AND lower(u.email) = lower(c.previous_email);

-- name: HasPendingAccountEmailChange :one
SELECT EXISTS(SELECT 1 FROM account_email_changes WHERE token_id = sqlc.arg(token_id));

-- name: ApplyAccountEmailChange :exec
UPDATE users SET email = sqlc.arg(email), password_reset_token = NULL, password_reset_expires = NULL,
  updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')
WHERE id = sqlc.arg(user_id) AND lower(email) = lower(sqlc.arg(previous_email));

-- name: InsertAccountLinkMail :exec
INSERT INTO mail_outbox (user_id, kind, recipient, name, link) VALUES (?, ?, ?, ?, ?);

-- name: InsertAccountChangeMail :exec
INSERT INTO account_change_mail (user_id, kind, recipient, name)
SELECT users.id, sqlc.arg(kind), COALESCE(NULLIF(CAST(sqlc.arg(previous_email) AS TEXT), ''), users.email), users.name
FROM users WHERE users.id = sqlc.arg(user_id);

-- name: ListPendingAccountMail :many
SELECT id, user_id, kind, recipient, name, link FROM mail_outbox
UNION ALL SELECT id, user_id, kind, recipient, name, '' FROM account_change_mail
ORDER BY id LIMIT 20;

-- name: DeleteAccountLinkMail :exec
DELETE FROM mail_outbox WHERE id = ?;

-- name: DeleteAccountChangeMail :exec
DELETE FROM account_change_mail WHERE id = ?;

-- name: DeleteUserAccountLinkMail :exec
DELETE FROM mail_outbox WHERE user_id = ?;

-- name: DeleteUserAccountLinkMailByKind :exec
DELETE FROM mail_outbox WHERE user_id = ? AND kind = ?;

-- name: PurgeRevokedAccountLinkMail :execresult
DELETE FROM mail_outbox WHERE NOT EXISTS (
  SELECT 1 FROM user_tokens t JOIN users u ON u.id = t.user_id
  WHERE t.user_id = mail_outbox.user_id AND t.kind = mail_outbox.kind AND u.deleted_at IS NULL
);
