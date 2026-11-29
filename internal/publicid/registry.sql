-- name: ReserveInteger :one
UPDATE public_id_sequences SET last_id = last_id + 1
WHERE namespace = ? AND last_id < 9223372036854775807 RETURNING last_id;

-- name: LastInteger :one
SELECT last_id FROM public_id_sequences WHERE namespace = ?;

-- name: FindReservation :one
SELECT public_id, retired FROM public_ids WHERE namespace = ? AND record_id = ?;

-- name: InsertReservation :execrows
INSERT INTO public_ids (namespace, record_id, public_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING;

-- name: ResolveReference :one
SELECT record_id FROM public_ids WHERE namespace = ? AND public_id = ? AND retired = 0;

-- name: LookupReference :one
SELECT public_id FROM public_ids WHERE namespace = ? AND record_id = ? AND retired = 0;
