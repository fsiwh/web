package controller

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/model/users"
	"golang.org/x/crypto/bcrypt"
)

// publicRef allocates the same registry entry that a production write creates.
// SQL fixtures run after migrations, so they must explicitly create their refs.
func publicRef(t *testing.T, db *sql.DB, namespace, recordID string) string {
	t.Helper()
	ref, err := publicid.Ensure(context.Background(), db, namespace, recordID)
	must(t, err)
	return ref
}

func seedPublicRefs(t *testing.T, db *sql.DB) {
	t.Helper()
	for namespace, table := range map[string]string{
		"users": "users", "members": "users", "roles": "functions",
		"posts": "discussion_posts", "comments": "discussion_comments",
		"events": "events", "albums": "events", "media": "media",
		"programs": "programs", "modules": "modules", "documents": "archive",
		"submissions":    "archive_requests",
		"study_programs": "study_programs",
	} {
		rows, err := db.Query("SELECT id FROM " + table)
		must(t, err)
		var ids []string
		for rows.Next() {
			var id string
			must(t, rows.Scan(&id))
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		must(t, err)
		for _, id := range ids {
			publicRef(t, db, namespace, id)
		}
	}
}

// htmlContains keeps markup assertions independent of template indentation.
func htmlContains(body, snippet string) bool {
	pattern := regexp.QuoteMeta(snippet)
	pattern = strings.ReplaceAll(pattern, " ", `\s+`)
	pattern = strings.ReplaceAll(pattern, ">", `\s*>\s*`)
	return regexp.MustCompile(pattern).MatchString(body)
}

// testApplication always uses the same migrated SQLite runtime as production.
func testApplication(t *testing.T, records ...users.User) (*Handler, *sql.DB) {
	t.Helper()
	db := controllerDB(t)
	hash := fixturePassword(t, "test password")
	seedAccount(t, db, database.CreateUserParams{ID: 900, Email: "admin@council.example.invalid", Name: "Administrator", Role: "admin", Active: 1, Password: hash}, true)
	seedAccount(t, db, database.CreateUserParams{ID: 901, Email: "other@council.example.invalid", Name: "Other administrator", Role: "admin", Active: 1, Password: hash}, true)
	if len(records) == 0 {
		records = []users.User{{ID: 42, Name: "Kim Muster", Email: "kim@students.example.invalid", Active: true}, {ID: 43, Name: "Alex Beispiel", Email: "alex@students.example.invalid", Active: true}}
	}
	for _, user := range records {
		seedAccount(t, db, database.CreateUserParams{ID: user.ID, Email: strings.ToLower(strings.TrimSpace(user.Email)), Name: user.Name, Role: "user", Active: 1, Password: hash}, user.Verified)
	}
	return newTestHandler(t, db, nil), db
}

func fixtureExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	must(t, err)
}

func seedExamCatalogue(t *testing.T, db *sql.DB) {
	t.Helper()
	fixtureExec(t, db, `INSERT INTO programs(id,name) VALUES(1,'Informatik'),(2,'Wirtschaftsinformatik'),(3,'Medieninformatik');
INSERT INTO study_programs(id,name) VALUES(1,'Informatik'),(2,'Wirtschaftsinformatik'),(3,'Medieninformatik');
INSERT INTO program_qualifications(legacy_program_id,study_program_id,degree) VALUES(1,1,'Bachelor'),(2,2,'Bachelor'),(3,3,'Bachelor');
INSERT INTO program_versions(program_id,name) VALUES(1,'2017'),(1,'2023'),(2,'2017'),(2,'2023'),(3,'2023');
INSERT INTO modules(id,program_id,name) VALUES(10,1,'Algorithmen und Datenstrukturen'),(11,2,'Datenbanken'),(12,1,'Mathematik I'),(13,3,'Web Engineering'),(14,1,'Betriebssysteme'),(15,2,'Software Engineering');
UPDATE modules SET alias='SQL' WHERE id=11;`)
	for i := 0; i < 6; i++ {
		version := "2023"
		if i >= 4 {
			version = "2017"
		}
		fixtureExec(t, db, `INSERT INTO archive(id,group_id,user_id,module_id,version,exam_date,access_key,mime_type,nbytes,checksum) VALUES(?,?,900,?,?, '2026-01-01',?, 'application/pdf',5,'test')`, 100+i, 100+i, 10+i, version, fmt.Sprint(i))
	}
	seedPublicRefs(t, db)
}

func setFixtureRole(t *testing.T, db *sql.DB, id int64, role string) {
	t.Helper()
	_, err := database.New(db).SetUserRole(t.Context(), database.SetUserRoleParams{ID: id, Role: role})
	must(t, err)
}

func fixturePassword(t *testing.T, password string) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	must(t, err)
	return string(hash)
}

func seedAccount(t *testing.T, db *sql.DB, args database.CreateUserParams, verified bool) {
	t.Helper()
	q := database.New(db)
	_, err := q.CreateUser(t.Context(), args)
	must(t, err)
	if verified {
		_, err := q.VerifyUser(t.Context(), args.ID)
		must(t, err)
	}
	publicRef(t, db, "users", fmt.Sprint(args.ID))
}
