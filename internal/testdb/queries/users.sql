-- name: UserMailLink :one
SELECT CAST(json_extract(payload, '$.link') AS TEXT) AS link FROM jobs
WHERE kind = 'mail'
  AND json_extract(payload, '$.to') = sqlc.arg(recipient)
  AND json_extract(payload, '$.type') = sqlc.arg(kind)
ORDER BY id DESC LIMIT 1;
