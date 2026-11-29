package posts

import (
	"fmt"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testdb"
)

func TestSQLPostFiltersPrecedePagingAndCommentsAreBounded(t *testing.T) {
	db := postDB(t, testdb.Path(t))
	execFixture(t, db, `INSERT INTO users(id,email,name,password,private) VALUES
		(1,'public@council.example.invalid','Public','unused',0),
		(2,'private@council.example.invalid','Private','unused',1)`)
	execFixture(t, db, `WITH RECURSIVE ids(id) AS (SELECT 1 UNION ALL SELECT id+1 FROM ids WHERE id<45)
		INSERT INTO discussion_posts(id,title,body,user_id,type,created_at,pinned,deleted_at)
		SELECT id,'Title '||id,'token',1,CASE WHEN id<=30 THEN 'discussion' ELSE 'news' END,'2026-01-01T00:00:00Z',id=1,
		CASE WHEN id=5 THEN '2026-01-01T00:00:00Z' END FROM ids;
		INSERT INTO discussion_post_tags(post_id,tag) SELECT id,'match' FROM discussion_posts;
		INSERT INTO discussion_posts(id,title,body,user_id) VALUES (46,'Tag missing','token',1),(47,'Private author','token match',2)`)
	for id := 1; id <= 47; id++ {
		reference(t, db, "posts", fmt.Sprint(id))
	}
	reference(t, db, "users", "1")
	reference(t, db, "users", "2")
	s := NewService(db)

	ctx := t.Context()
	seen := map[string]bool{}
	for page := 1; page <= 5; page++ {
		records, total, err := s.FindPage(ctx, Filter{Type: "discussion", Query: "TOKEN\u2003match", AuthorID: 1}, page, 7)
		want := 7
		if page == 5 {
			want = 1
		}
		if err != nil || total != 29 || len(records) != want {
			t.Fatalf("page %d: %d records total %d %v", page, len(records), total, err)
		}
		if page == 1 && records[0].InternalID != "1" {
			t.Fatal("pinned ordering lost")
		}
		for _, p := range records {
			if seen[p.ID] || p.InternalID == "5" {
				t.Fatal("duplicate or deleted result")
			}
			seen[p.ID] = true
		}
	}
	if len(seen) != 29 {
		t.Fatal("missing results")
	}
	if records, total, err := s.FindPage(ctx, Filter{AuthorID: 2}, 1, 10); err != nil || total != 0 || len(records) != 0 {
		t.Fatalf("private author filter: %+v total %d %v", records, total, err)
	}
	execFixture(t, db, `WITH RECURSIVE ids(id) AS (SELECT 1 UNION ALL SELECT id+1 FROM ids WHERE id<25)
		INSERT INTO discussion_comments(id,post_id,user_id,text,created_at)
		SELECT id,1,1,'Comment','2026-01-01T00:00:00Z' FROM ids`)
	for id := 1; id <= 25; id++ {
		reference(t, db, "comments", fmt.Sprint(id))
	}
	post := reference(t, db, "posts", "1")
	thread, total, err := s.LookupPage(ctx, post, 2)
	if err != nil || total != 25 || len(thread.Replies) != 5 || thread.Replies[0].ID != reference(t, db, "comments", "5") {
		t.Fatalf("comment page: %+v %d %v", thread, total, err)
	}
	page, err := s.CommentPage(ctx, post, reference(t, db, "comments", "1"))
	if err != nil || page != 2 {
		t.Fatalf("comment redirect page %d %v", page, err)
	}
}
