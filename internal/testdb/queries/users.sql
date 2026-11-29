-- name: UserMailLink :one
SELECT link FROM mail_outbox
WHERE recipient = sqlc.arg(recipient) AND kind = sqlc.arg(kind)
ORDER BY id DESC LIMIT 1;
