-- +goose Up

DROP VIEW IF EXISTS archive_placements;
DROP TABLE IF EXISTS regulations;
DROP TABLE IF EXISTS exam_aliases;
DROP TABLE IF EXISTS exam_group_aliases;

CREATE VIEW archive_placements AS
SELECT archive_id, module_id, version FROM exam_modules
UNION ALL
SELECT e.id, e.module_id, e.version FROM exams AS e
WHERE NOT EXISTS (SELECT 1 FROM exam_modules AS m WHERE m.archive_id = e.id);

-- +goose Down
SELECT 1;
