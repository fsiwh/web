package posts

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/testdb"
)

func postDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := database.NewConnection(path)
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func execFixture(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	mustSucceed(t, err)
}

func mustSucceed(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPersistentPosts(t *testing.T) {
	ctx := t.Context()
	path := testdb.Path(t)
	db := postDB(t, path)
	execFixture(t, db, `INSERT INTO users(id,email,name,password,role,active,verified,private) VALUES
	(1,'author@council.example.invalid','Autor','unused','user',1,1,0),
	(2,'other@council.example.invalid','Andere','unused','user',1,1,0),
	(3,'editor@council.example.invalid','Redaktion','unused','editor',1,1,0),
	(4,'admin@council.example.invalid','Admin','unused','admin',1,1,0),
	(5,'inactive@council.example.invalid','Inaktiv','unused','user',0,1,0),
	(6,'unverified@council.example.invalid','Unbestätigt','unused','user',1,0,0),
	(7,'private@council.example.invalid','Vertraulich','unused','user',1,1,1);
	INSERT INTO discussion_posts(id,title,body,user_id,type) VALUES(203823111852785665,'Alter Beitrag','Bestehender Text.',1,'discussion')`)
	reference(t, db, "users", "1")
	reference(t, db, "users", "7")
	s := NewService(db)
	oldRef := reference(t, db, "posts", "203823111852785665")
	old, err := s.Lookup(ctx, oldRef)
	if err != nil || old.ID != oldRef {
		t.Fatalf("compatible ID: %+v %v", old, err)
	}
	d := Draft{Title: "Neues Treffen", Body: "Ein langer Beitrag.", Type: "discussion", Tags: "Studium, Treffen, Studium"}
	rich := `<p><strong>Ein langer Beitrag.</strong></p><script>alert(1)</script><a href="javascript:alert(2)">Link</a>`
	save := func(user int64, id string, draft Draft) string {
		t.Helper()
		id, err := s.Save(ctx, user, id, draft, rich)
		mustSucceed(t, err)
		return id
	}
	reply := func(user int64, post, id, text string) string {
		t.Helper()
		id, err := s.SaveComment(ctx, user, post, id, text)
		mustSucceed(t, err)
		return id
	}
	post := save(1, "", d)
	if !publicid.Valid(post) {
		t.Fatalf("noncanonical public post ID %q", post)
	}
	if _, err := s.Lookup(ctx, old.InternalID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("decimal alias accepted: %v", err)
	}
	if _, err := s.Save(ctx, 1, old.InternalID, d, rich); !errors.Is(err, ErrNotFound) {
		t.Fatalf("decimal edit alias accepted: %v", err)
	}
	for _, user := range []int64{0, 5, 6, 99} {
		if _, err := s.Save(ctx, user, "", d, rich); !errors.Is(err, ErrForbidden) {
			t.Fatalf("user %d: %v", user, err)
		}
	}
	if _, err := s.Save(ctx, 2, post, d, rich); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	d.Title = "Geändertes Treffen"
	for _, user := range []int64{1, 3, 4} {
		save(user, post, d)
	}
	if _, err := s.Save(ctx, 1, post, d, `<p>kurz</p>`); err == nil {
		t.Fatal("accepted short visible body")
	}
	bad := d
	bad.Type = "event"
	if _, err := s.Save(ctx, 1, post, bad, rich); err == nil {
		t.Fatal("converted discussion to event")
	}
	if _, err := s.Save(ctx, 1, "", bad, rich); err == nil {
		t.Fatal("created event as a discussion post")
	}
	bad.Type = "news"
	if _, err := s.Save(ctx, 1, "", bad, rich); !errors.Is(err, ErrForbidden) {
		t.Fatal("ordinary member published announcement")
	}
	news := save(3, "", bad)
	if _, err := s.Save(ctx, 1, news, d, rich); !errors.Is(err, ErrForbidden) {
		t.Fatal("ordinary member changed announcement")
	}
	comment := reply(7, post, "", "Kommentar mit <script>Text</script>.")
	if !publicid.Valid(comment) {
		t.Fatalf("noncanonical public comment ID %q", comment)
	}
	for _, user := range []int64{0, 2, 5, 6} {
		if _, err := s.SaveComment(ctx, user, post, comment, "Ein anderer Text."); !errors.Is(err, ErrForbidden) {
			t.Fatalf("comment edit user %d: %v", user, err)
		}
	}
	for _, user := range []int64{3, 7, 4} {
		reply(user, post, comment, "Bearbeiteter Kommentar.")
	}
	if _, err := s.SaveComment(ctx, 7, post, comment, "  "); err == nil {
		t.Fatal("accepted empty comment")
	}
	if _, err := s.SaveComment(ctx, 1, oldRef, comment, "Falscher Beitrag."); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.SaveComment(ctx, 1, "999", "", "Fehlender Beitrag."); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	mustSucceed(t, db.Close())
	db = postDB(t, path)
	s = NewService(db)
	thread, err := s.Lookup(ctx, post)
	mustSucceed(t, err)
	if thread.Author != "Autor" || thread.AuthorID != 1 || thread.BodyFormat != "html" || !strings.Contains(thread.Body, "<strong>") || strings.Contains(thread.Body, "script") || strings.Contains(thread.Body, "alert") {
		t.Fatalf("persisted body and author: %+v", thread)
	}
	if thread.Title != "Geändertes Treffen" || thread.Type != "discussion" || len(thread.Tags) != 2 {
		t.Fatalf("persisted discussion: %+v", thread)
	}
	if len(thread.Replies) != 1 || thread.Comments != 1 || thread.Replies[0].ID != comment || thread.Replies[0].Author != "Anonym" || thread.Replies[0].Text != "Bearbeiteter Kommentar." {
		t.Fatalf("persisted comments: %+v", thread.Replies)
	}
	list, _, err := s.FindPage(ctx, Filter{Query: "Treffen Studium", Type: "discussion"}, 1, 20)
	if err != nil || len(list) != 1 || list[0].ID != post {
		t.Fatalf("persisted tags are not searchable: %+v %v", list, err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM activities WHERE target_id=?`, thread.InternalID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("atomic activities: %d %v", count, err)
	}
	execFixture(t, db, `UPDATE discussion_posts SET deleted_at='2026-10-17T00:00:00Z' WHERE id=?`, thread.InternalID)
	if _, err := s.Lookup(ctx, post); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.SaveComment(ctx, 1, post, "", "Nicht mehr verfügbar."); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestDeletedPostAndCommentKeysAreNeverReused(t *testing.T) {
	ctx := t.Context()
	db := postDB(t, testdb.Path(t))
	execFixture(t, db, `INSERT INTO users(id,email,name,password,active,verified) VALUES(1,'author@council.example.invalid','Autor','unused',1,1)`)
	reference(t, db, "users", "1")
	s := NewService(db)
	draft := Draft{Title: "Neues Treffen", Body: "Ein langer Beitrag.", Type: "discussion"}
	create := func() (string, string) {
		t.Helper()
		id, err := s.Save(ctx, 1, "", draft, "")
		mustSucceed(t, err)
		post, err := s.Lookup(ctx, id)
		mustSucceed(t, err)
		return id, post.InternalID
	}
	first, internal := create()
	execFixture(t, db, `DELETE FROM discussion_posts WHERE id=?`, internal)
	post, next := create()
	if post == first || next == internal {
		t.Fatal("deleted post identity was reused")
	}
	_, err := s.Save(ctx, 1, post, draft, "")
	mustSucceed(t, err)
	comment := func() (string, string) {
		t.Helper()
		id, err := s.SaveComment(ctx, 1, post, "", "New comment")
		mustSucceed(t, err)
		var internal string
		mustSucceed(t, db.QueryRow(`SELECT id FROM discussion_comments WHERE post_id=?`, next).Scan(&internal))
		return id, internal
	}
	first, internal = comment()
	execFixture(t, db, `DELETE FROM discussion_comments WHERE id=?`, internal)
	id, current := comment()
	if id == first || current == internal {
		t.Fatal("deleted comment identity was reused")
	}
	_, err = s.SaveComment(ctx, 1, post, id, "Updated comment")
	mustSucceed(t, err)
}
