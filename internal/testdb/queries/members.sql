-- name: InvitationLink :one
SELECT CAST(json_extract(payload, '$.link') AS TEXT) AS link FROM jobs WHERE kind = 'mail' AND json_extract(payload, '$.type') = 'verify';

-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: CountFunctions :one
SELECT count(*) FROM roles;

-- name: CountAssignments :one
SELECT count(*) FROM members;

-- name: CountTokens :one
SELECT count(*) FROM tokens;

-- name: CountMail :one
SELECT count(*) FROM jobs WHERE kind = 'mail';

-- name: PublicName :one
SELECT public_name FROM users WHERE id = ?;

-- name: Account :one
SELECT name, email, role FROM users WHERE id = ?;

-- name: SeedProjectionUsers :exec
INSERT INTO users(id,email,name,password,role,verified,active,public_name,public_email,deleted_at) VALUES
			(1,'alex-login@example.invalid','Alex Account','!','editor',1,1,'Alex Public','alex-public@example.invalid',NULL),
			(2,'robin-login@example.invalid','Robin Example','!','user',1,1,'','',NULL),
			(3,'deleted@example.invalid','Deleted Example','!','editor',1,1,'','','2000-01-01T00:00:00Z'),
			(4,'outside@example.invalid','Outside Member','!','editor',1,1,'','',NULL),
			(5,'unverified@example.invalid','Unverified Actor','!','editor',0,1,'','',NULL),
			(6,'inactive@example.invalid','Inactive Actor','!','editor',1,0,'','',NULL);

-- name: SeedProjectionOrganization :exec
INSERT INTO orgs(id,name) VALUES(2,'Other Council');

-- name: SeedProjectionRoles :exec
INSERT INTO roles(id,group_name,title,email,position,organization_id) VALUES
	('finance','board','Finance','finance@example.invalid',0,1),
	('sport','departments','Sport','',1,1),
	('other','departments','Other Council Role','',2,2);

-- name: SeedProjectionAssignments :exec
INSERT INTO members(user_id,function_id,position) VALUES
	(2,'finance',0),(1,'finance',1),(3,'finance',2),(1,'sport',0),(2,'sport',1),(4,'other',0);

-- name: SeedOrderUsers :exec
INSERT INTO users(id,email,name,password) VALUES
				(1,'alex@example.invalid','Alex Example','!'),(2,'robin@example.invalid','Robin Example','!'),(3,'sam@example.invalid','Sam Example','!');

-- name: SeedOrderRoles :exec
INSERT INTO roles(id,group_name,title,position) VALUES ('finance','board','Finance',0);

-- name: SeedOrderAssignments :exec
INSERT INTO members(user_id,function_id,position) VALUES (1,'finance',0),(3,'finance',1);
