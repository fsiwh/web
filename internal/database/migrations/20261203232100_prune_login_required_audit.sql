-- +goose Up

DELETE FROM audit
WHERE event = 'access.denied'
  AND json_extract(details, '$.reason') = 'login_required';

-- +goose Down
SELECT 1;
