-- name: GetPostWriterRole :one
SELECT role FROM users
WHERE id = sqlc.arg(user_id) AND active = 1 AND verified = 1 AND deleted_at IS NULL;

-- name: GetDiscussionThread :one
SELECT p.id, p.title, p.body, p.body_format, p.user_id,
       CAST(CASE WHEN u.private = 1 OR u.deleted_at IS NOT NULL THEN 'Anonym' ELSE u.name END AS TEXT) AS author,
       p.created_at, p.updated_at, p.type,
       CAST(COALESCE(p.event_date, '') AS TEXT) AS event_date,
       CAST(COALESCE(p.location, '') AS TEXT) AS location,
       CAST((SELECT COUNT(*) FROM discussion_comments c WHERE c.post_id = p.id AND c.deleted_at IS NULL) AS INTEGER) AS comments,
       CAST(COALESCE((SELECT SUM(vote) FROM discussion_votes WHERE post_id = p.id), 0) AS INTEGER) AS votes,
       CAST(COALESCE((SELECT vote FROM discussion_votes WHERE post_id = p.id AND discussion_votes.user_id = sqlc.arg(viewer_id)), 0) AS INTEGER) AS user_vote,
       CAST(u.private = 0 AND u.deleted_at IS NULL AS INTEGER) AS author_public
FROM discussion_posts p JOIN users u ON u.id = p.user_id
WHERE p.deleted_at IS NULL AND p.id = sqlc.arg(post_id);

-- name: ListDiscussionPostTags :many
SELECT tag FROM discussion_post_tags WHERE post_id = sqlc.arg(post_id) ORDER BY tag;

-- name: ListDiscussionComments :many
SELECT c.id, c.user_id,
       CAST(CASE WHEN u.private = 1 OR u.deleted_at IS NOT NULL THEN 'Anonym' ELSE u.name END AS TEXT) AS author,
       c.text, c.created_at, c.updated_at,
       CAST(COALESCE((SELECT SUM(vote) FROM discussion_comment_votes WHERE comment_id = c.id), 0) AS INTEGER) AS votes,
       CAST(COALESCE((SELECT vote FROM discussion_comment_votes WHERE comment_id = c.id AND discussion_comment_votes.user_id = sqlc.arg(viewer_id)), 0) AS INTEGER) AS user_vote,
       CAST(u.private = 0 AND u.deleted_at IS NULL AS INTEGER) AS author_public
FROM discussion_comments c JOIN users u ON u.id = c.user_id
WHERE c.post_id = sqlc.arg(post_id) AND c.deleted_at IS NULL
ORDER BY c.created_at DESC, c.id DESC LIMIT 20 OFFSET sqlc.arg(page_offset);

-- name: GetDiscussionPost :one
SELECT user_id, type, title FROM discussion_posts WHERE id = sqlc.arg(post_id) AND deleted_at IS NULL;

-- name: GetDiscussionCommentOwner :one
SELECT user_id FROM discussion_comments
WHERE id = sqlc.arg(comment_id) AND post_id = sqlc.arg(post_id) AND deleted_at IS NULL;

-- name: CreateDiscussionPost :exec
INSERT INTO discussion_posts(id, title, body, body_format, user_id, type, event_date, location)
VALUES (sqlc.arg(id), sqlc.arg(title), sqlc.arg(body), sqlc.arg(body_format), sqlc.arg(user_id), sqlc.arg(type), '', sqlc.arg(location));

-- name: UpdateDiscussionPost :exec
UPDATE discussion_posts SET title = sqlc.arg(title), body = sqlc.arg(body), body_format = sqlc.arg(body_format),
       type = sqlc.arg(type), event_date = '', location = sqlc.arg(location)
WHERE id = sqlc.arg(id);

-- name: ClearDiscussionPostTags :exec
DELETE FROM discussion_post_tags WHERE post_id = sqlc.arg(post_id);

-- name: AddDiscussionPostTag :exec
INSERT OR IGNORE INTO discussion_post_tags(post_id, tag) VALUES (sqlc.arg(post_id), sqlc.arg(tag));

-- name: CreateDiscussionComment :exec
INSERT INTO discussion_comments(id, post_id, user_id, text)
VALUES (sqlc.arg(id), sqlc.arg(post_id), sqlc.arg(user_id), sqlc.arg(text));

-- name: UpdateDiscussionComment :exec
UPDATE discussion_comments SET text = sqlc.arg(text) WHERE id = sqlc.arg(id) AND post_id = sqlc.arg(post_id);

-- name: AddDiscussionActivity :exec
INSERT INTO activities(user_id, type, target_id, target_name)
VALUES (sqlc.arg(user_id), sqlc.arg(type), sqlc.arg(target_id), sqlc.arg(target_name));

-- name: CountPrecedingDiscussionComments :one
SELECT CAST((SELECT COUNT(*) FROM discussion_comments preceding
             WHERE preceding.post_id = c.post_id AND preceding.deleted_at IS NULL
               AND (preceding.created_at > c.created_at OR (preceding.created_at = c.created_at AND preceding.id > c.id))) AS INTEGER)
FROM discussion_comments c JOIN discussion_posts p ON p.id = c.post_id AND p.deleted_at IS NULL
WHERE c.id = sqlc.arg(comment_id) AND c.post_id = sqlc.arg(post_id) AND c.deleted_at IS NULL;

-- name: CountDiscussionPosts :one
SELECT COUNT(*) FROM discussion_posts p JOIN users u ON u.id = p.user_id
WHERE p.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM json_each(CAST(sqlc.arg(terms) AS TEXT)) AS term
    WHERE instr(lower(p.title || ' ' || p.body), term.value) = 0
      AND NOT EXISTS (SELECT 1 FROM discussion_post_tags t WHERE t.post_id = p.id AND instr(lower(t.tag), term.value) > 0)
  );

-- name: ListDiscussionPosts :many
SELECT p.id, p.title, p.body, p.body_format, p.user_id,
       CAST(CASE WHEN u.private = 1 OR u.deleted_at IS NOT NULL THEN 'Anonym' ELSE u.name END AS TEXT) AS author,
       p.created_at, p.updated_at, p.type,
       CAST(COALESCE(p.event_date, '') AS TEXT) AS event_date,
       CAST(COALESCE(p.location, '') AS TEXT) AS location,
       CAST((SELECT COUNT(*) FROM discussion_comments c WHERE c.post_id = p.id AND c.deleted_at IS NULL) AS INTEGER) AS comments,
       CAST(COALESCE((SELECT SUM(vote) FROM discussion_votes WHERE post_id = p.id), 0) AS INTEGER) AS votes,
       CAST(COALESCE((SELECT vote FROM discussion_votes WHERE post_id = p.id AND discussion_votes.user_id = sqlc.arg(viewer_id)), 0) AS INTEGER) AS user_vote,
       CAST(u.private = 0 AND u.deleted_at IS NULL AS INTEGER) AS author_public
FROM discussion_posts p JOIN users u ON u.id = p.user_id
WHERE p.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM json_each(CAST(sqlc.arg(terms) AS TEXT)) AS term
    WHERE instr(lower(p.title || ' ' || p.body), term.value) = 0
      AND NOT EXISTS (SELECT 1 FROM discussion_post_tags t WHERE t.post_id = p.id AND instr(lower(t.tag), term.value) > 0)
  )
ORDER BY p.pinned DESC, p.created_at DESC, p.id DESC
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountDiscussionPostsByType :one
SELECT COUNT(*) FROM discussion_posts p JOIN users u ON u.id = p.user_id
WHERE p.deleted_at IS NULL
  AND p.type = sqlc.arg(post_type)
  AND NOT EXISTS (
    SELECT 1 FROM json_each(CAST(sqlc.arg(terms) AS TEXT)) AS term
    WHERE instr(lower(p.title || ' ' || p.body), term.value) = 0
      AND NOT EXISTS (SELECT 1 FROM discussion_post_tags t WHERE t.post_id = p.id AND instr(lower(t.tag), term.value) > 0)
  );

-- name: ListDiscussionPostsByType :many
SELECT p.id, p.title, p.body, p.body_format, p.user_id,
       CAST(CASE WHEN u.private = 1 OR u.deleted_at IS NOT NULL THEN 'Anonym' ELSE u.name END AS TEXT) AS author,
       p.created_at, p.updated_at, p.type,
       CAST(COALESCE(p.event_date, '') AS TEXT) AS event_date,
       CAST(COALESCE(p.location, '') AS TEXT) AS location,
       CAST((SELECT COUNT(*) FROM discussion_comments c WHERE c.post_id = p.id AND c.deleted_at IS NULL) AS INTEGER) AS comments,
       CAST(COALESCE((SELECT SUM(vote) FROM discussion_votes WHERE post_id = p.id), 0) AS INTEGER) AS votes,
       CAST(COALESCE((SELECT vote FROM discussion_votes WHERE post_id = p.id AND discussion_votes.user_id = sqlc.arg(viewer_id)), 0) AS INTEGER) AS user_vote,
       CAST(u.private = 0 AND u.deleted_at IS NULL AS INTEGER) AS author_public
FROM discussion_posts p JOIN users u ON u.id = p.user_id
WHERE p.deleted_at IS NULL
  AND p.type = sqlc.arg(post_type)
  AND NOT EXISTS (
    SELECT 1 FROM json_each(CAST(sqlc.arg(terms) AS TEXT)) AS term
    WHERE instr(lower(p.title || ' ' || p.body), term.value) = 0
      AND NOT EXISTS (SELECT 1 FROM discussion_post_tags t WHERE t.post_id = p.id AND instr(lower(t.tag), term.value) > 0)
  )
ORDER BY p.pinned DESC, p.created_at DESC, p.id DESC
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountDiscussionPostsByAuthor :one
SELECT COUNT(*) FROM discussion_posts p JOIN users u ON u.id = p.user_id
WHERE p.deleted_at IS NULL
  AND (CAST(sqlc.arg(post_type) AS TEXT) = '' OR p.type = sqlc.arg(post_type))
  AND p.user_id = sqlc.arg(author_id) AND u.private = 0 AND u.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM json_each(CAST(sqlc.arg(terms) AS TEXT)) AS term
    WHERE instr(lower(p.title || ' ' || p.body), term.value) = 0
      AND NOT EXISTS (SELECT 1 FROM discussion_post_tags t WHERE t.post_id = p.id AND instr(lower(t.tag), term.value) > 0)
  );

-- name: ListDiscussionPostsByAuthor :many
SELECT p.id, p.title, p.body, p.body_format, p.user_id,
       CAST(CASE WHEN u.private = 1 OR u.deleted_at IS NOT NULL THEN 'Anonym' ELSE u.name END AS TEXT) AS author,
       p.created_at, p.updated_at, p.type,
       CAST(COALESCE(p.event_date, '') AS TEXT) AS event_date,
       CAST(COALESCE(p.location, '') AS TEXT) AS location,
       CAST((SELECT COUNT(*) FROM discussion_comments c WHERE c.post_id = p.id AND c.deleted_at IS NULL) AS INTEGER) AS comments,
       CAST(COALESCE((SELECT SUM(vote) FROM discussion_votes WHERE post_id = p.id), 0) AS INTEGER) AS votes,
       CAST(COALESCE((SELECT vote FROM discussion_votes WHERE post_id = p.id AND discussion_votes.user_id = sqlc.arg(viewer_id)), 0) AS INTEGER) AS user_vote,
       CAST(u.private = 0 AND u.deleted_at IS NULL AS INTEGER) AS author_public
FROM discussion_posts p JOIN users u ON u.id = p.user_id
WHERE p.deleted_at IS NULL
  AND (CAST(sqlc.arg(post_type) AS TEXT) = '' OR p.type = sqlc.arg(post_type))
  AND p.user_id = sqlc.arg(author_id) AND u.private = 0 AND u.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM json_each(CAST(sqlc.arg(terms) AS TEXT)) AS term
    WHERE instr(lower(p.title || ' ' || p.body), term.value) = 0
      AND NOT EXISTS (SELECT 1 FROM discussion_post_tags t WHERE t.post_id = p.id AND instr(lower(t.tag), term.value) > 0)
  )
ORDER BY p.pinned DESC, p.created_at DESC, p.id DESC
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: DeleteDiscussionVote :exec
DELETE FROM discussion_votes WHERE post_id = sqlc.arg(post_id) AND user_id = sqlc.arg(user_id);

-- name: SetDiscussionVote :exec
INSERT INTO discussion_votes(post_id, user_id, vote) VALUES (sqlc.arg(post_id), sqlc.arg(user_id), sqlc.arg(vote))
ON CONFLICT(post_id, user_id) DO UPDATE SET vote = excluded.vote;

-- name: DeleteDiscussionCommentVote :exec
DELETE FROM discussion_comment_votes WHERE comment_id = sqlc.arg(comment_id) AND user_id = sqlc.arg(user_id);

-- name: SetDiscussionCommentVote :exec
INSERT INTO discussion_comment_votes(comment_id, user_id, vote) VALUES (sqlc.arg(comment_id), sqlc.arg(user_id), sqlc.arg(vote))
ON CONFLICT(comment_id, user_id) DO UPDATE SET vote = excluded.vote;
