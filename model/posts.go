package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/content"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/urls"
)

type Post struct {
	InternalID, AuthorPublicID, ID, Title, Body, Author, Created, Type, BodyFormat string
	AuthorID                                                                       int64
	AuthorPublic                                                                   bool
	Comments, Votes, UserVote                                                      int
	Tags                                                                           []string
}

type PostFilter struct {
	Query, Type string
	AuthorID    int64
}

type Comment struct {
	InternalID, AuthorPublicID, ID string
	Author                         string `json:"user_name"`
	Text                           string
	Created                        string `json:"created_at"`
	Updated                        string `json:"updated_at"`
	AuthorID                       int64
	AuthorPublic, CanEdit          bool
	Votes, UserVote                int
}

func (c Comment) Edited() bool { return c.Updated != "" && c.Updated != c.Created }

type Thread struct {
	Post
	Updated   string
	EventDate string `json:"event_date"`
	Location  string
	Replies   []Comment `json:"comments"`
}

func (t Thread) Edited() bool { return t.Updated != "" && t.Updated != t.Created }

type PostDraft struct {
	Title, Body, Type, Tags, Date, Time, Location string
}

func (d PostDraft) Validate() []FieldError {
	errs := content.ValidateText(d.Title, d.Body)
	if d.Type != "discussion" && d.Type != "news" && d.Type != "event" {
		errs = append(errs, FieldError{Field: "type", Message: "Wähle eine Beitragsart aus."})
	}
	if d.Type == "event" {
		errs = append(errs, content.ValidateSchedule(d.Date, d.Time)...)
	}
	return errs
}

type Posts struct {
	db *sql.DB
	q  *database.Queries
}

func NewPosts(db *sql.DB) *Posts { return &Posts{db: db, q: database.New(db)} }

func postPermission(ctx context.Context, q *database.Queries, user, owner int64) error {
	role, err := q.GetPostWriterRole(ctx, user)
	if err != nil {
		return mapNoRows(err, ErrForbidden)
	}
	if owner != 0 && owner != user && !isEditorial(role) {
		return ErrForbidden
	}
	return nil
}

func (s *Posts) CanWrite(ctx context.Context, user, owner int64, _ bool) error {
	return postPermission(ctx, s.q, user, owner)
}

func (s *Posts) CanPublish(ctx context.Context, user int64) error {
	return requireEditorialRole(ctx, s.q, user)
}

func viewerID(viewer []int64) int64 {
	if len(viewer) > 0 {
		return viewer[0]
	}
	return 0
}

func threadFromRow(row database.GetPostThreadRow) Thread {
	return Thread{
		Post: Post{
			InternalID: strconv.FormatInt(row.ID, 10), Title: row.Title, Body: readRichBody(row.Body, row.BodyFormat), BodyFormat: row.BodyFormat,
			AuthorID: row.UserID, Author: row.Author, AuthorPublic: row.AuthorPublic != 0, Created: row.CreatedAt,
			Type: row.Type, Comments: int(row.Comments), Votes: int(row.Votes), UserVote: int(row.UserVote),
		},
		Updated: row.UpdatedAt, EventDate: row.EventDate, Location: row.Location,
	}
}

func (s *Posts) postReferences(ctx context.Context, id int64, t *Post) error {
	var err error
	if t.ID, err = publicid.Lookup(ctx, s.db, "posts", t.InternalID); err != nil {
		return err
	}
	if t.AuthorPublicID, err = lookupID(ctx, s.db, "users", t.AuthorID); err != nil {
		return err
	}
	t.Tags, err = s.q.ListPostTags(ctx, id)
	return err
}

func (s *Posts) Lookup(ctx context.Context, post string, viewer ...int64) (Thread, error) {
	t, _, err := s.LookupPage(ctx, post, 1, viewer...)
	return t, err
}

func (s *Posts) LookupPage(ctx context.Context, post string, page int, viewer ...int64) (Thread, int, error) {
	postID, err := resolveIntID(ctx, s.db, "posts", post)
	if err != nil {
		return Thread{}, 0, err
	}
	row, err := s.q.GetPostThread(ctx, database.GetPostThreadParams{ViewerID: viewerID(viewer), PostID: postID})
	if err != nil {
		return Thread{}, 0, notFound(err)
	}
	t := threadFromRow(row)
	if err := s.postReferences(ctx, postID, &t.Post); err != nil {
		return t, 0, err
	}
	offset, _ := pageOffsetLimit(page, 20, t.Comments)
	rows, err := s.q.ListComments(ctx, database.ListCommentsParams{ViewerID: viewerID(viewer), PostID: postID, PageOffset: offset})
	if err != nil {
		return t, 0, err
	}
	for _, r := range rows {
		c := Comment{
			InternalID: strconv.FormatInt(r.ID, 10), AuthorID: r.UserID, Author: r.Author, Text: r.Text,
			Created: r.CreatedAt, Updated: r.UpdatedAt, Votes: int(r.Votes), UserVote: int(r.UserVote), AuthorPublic: r.AuthorPublic != 0,
		}
		if c.ID, err = publicid.Lookup(ctx, s.db, "comments", c.InternalID); err != nil {
			return t, 0, err
		}
		if c.AuthorPublicID, err = lookupID(ctx, s.db, "users", c.AuthorID); err != nil {
			return t, 0, err
		}
		t.Replies = append(t.Replies, c)
	}
	return t, t.Comments, nil
}

func (s *Posts) Save(ctx context.Context, user int64, post string, d PostDraft, rich string) (string, error) {
	ref, err := withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (string, error) {
		var postID int64
		var existing database.GetPostRow
		if post != "" {
			var err error
			if postID, err = resolveIntID(ctx, tx, "posts", post); err != nil {
				return "", err
			}
			if existing, err = q.GetPost(ctx, postID); err != nil {
				return "", notFound(err)
			}
		}
		if err := postPermission(ctx, q, user, existing.UserID); err != nil {
			return "", err
		}
		if d.Type == "event" || existing.Type == "event" {
			return "", &ValidationError{Fields: []FieldError{{Field: "body", Message: "Veranstaltungen werden im Veranstaltungsbereich verwaltet."}}}
		}
		if d.Type == "news" || existing.Type == "news" {
			if err := requireEditorialRole(ctx, q, user); err != nil {
				return "", err
			}
		}
		d.Title = strings.TrimSpace(d.Title)
		body, visible, format := prepareRichBody(d.Body, rich)
		d.Body = visible
		if fields := d.Validate(); len(fields) > 0 {
			return "", &ValidationError{Fields: fields}
		}
		location := strings.TrimSpace(d.Location)
		var err error
		if post == "" {
			if postID, err = publicid.NextInteger(ctx, tx, "posts"); err != nil {
				return "", err
			}
			err = q.CreatePost(ctx, database.CreatePostParams{
				ID: postID, Title: d.Title, Body: body, BodyFormat: format, UserID: user, Type: d.Type, Location: &location,
			})
		} else {
			err = q.UpdatePost(ctx, database.UpdatePostParams{
				ID: postID, Title: d.Title, Body: body, BodyFormat: format, Type: d.Type, Location: &location,
			})
		}
		if err != nil {
			return "", err
		}
		if err := q.ClearPostTags(ctx, postID); err != nil {
			return "", err
		}
		for _, tag := range strings.Split(d.Tags, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				if err := q.AddPostTag(ctx, database.AddPostTagParams{PostID: postID, Tag: tag}); err != nil {
					return "", err
				}
			}
		}
		return ensureIntID(ctx, tx, "posts", postID)
	})
	if err != nil {
		return "", err
	}
	eventName := audit.EventContentDiscussionSaved
	if d.Type == "news" {
		eventName = audit.EventContentNewsSaved
	}
	audit.Content(ctx, eventName, strings.TrimSpace(d.Title), urls.Post(ref))
	return ref, nil
}

func (s *Posts) SaveComment(ctx context.Context, user int64, post, comment, text string) (string, error) {
	edited := comment != ""
	var postID int64
	var title string
	ref, err := withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (string, error) {
		var err error
		if postID, err = resolveIntID(ctx, tx, "posts", post); err != nil {
			return "", err
		}
		existing, err := q.GetPost(ctx, postID)
		if err != nil {
			return "", notFound(err)
		}
		title = existing.Title
		var commentID, owner int64
		if edited {
			if commentID, err = resolveIntID(ctx, tx, "comments", comment); err != nil {
				return "", err
			}
			if owner, err = q.GetCommentOwner(ctx, database.GetCommentOwnerParams{CommentID: commentID, PostID: postID}); err != nil {
				return "", notFound(err)
			}
		}
		if err := postPermission(ctx, q, user, owner); err != nil {
			return "", err
		}
		text = strings.TrimSpace(text)
		if n := utf8.RuneCountInString(text); n < 1 || n > 10000 {
			return "", &ValidationError{Fields: []FieldError{{Field: "text", Message: "Der Kommentar muss zwischen 1 und 10.000 Zeichen lang sein."}}}
		}
		if !edited {
			if commentID, err = publicid.NextInteger(ctx, tx, "comments"); err != nil {
				return "", err
			}
			err = q.CreateComment(ctx, database.CreateCommentParams{ID: commentID, PostID: postID, UserID: user, Text: text})
		} else {
			err = q.UpdateComment(ctx, database.UpdateCommentParams{Text: text, ID: commentID, PostID: postID})
		}
		if err != nil {
			return "", err
		}
		return ensureIntID(ctx, tx, "comments", commentID)
	})
	if err != nil {
		return "", err
	}
	if edited {
		if postRef, err := lookupID(ctx, s.db, "posts", postID); err == nil {
			audit.Content(ctx, audit.EventContentCommentEdited, title, urls.Post(postRef))
		}
	}
	return ref, nil
}

func (s *Posts) CommentPage(ctx context.Context, post, comment string) (int, error) {
	postID, err := resolveIntID(ctx, s.db, "posts", post)
	if err != nil {
		return 0, err
	}
	commentID, err := resolveIntID(ctx, s.db, "comments", comment)
	if err != nil {
		return 0, err
	}
	before, err := s.q.CountPrecedingComments(ctx, database.CountPrecedingCommentsParams{CommentID: commentID, PostID: postID})
	return int(before)/20 + 1, notFound(err)
}

func (s *Posts) FindPage(ctx context.Context, f PostFilter, page, size int, viewer ...int64) ([]Post, int, error) {
	termsBytes, _ := json.Marshal(strings.Fields(strings.ToLower(f.Query)))
	terms := string(termsBytes)
	var count int64
	var err error
	switch {
	case f.AuthorID != 0:
		count, err = s.q.CountPostsByAuthor(ctx, database.CountPostsByAuthorParams{PostType: f.Type, AuthorID: f.AuthorID, Terms: terms})
	case f.Type != "":
		count, err = s.q.CountPostsByType(ctx, database.CountPostsByTypeParams{PostType: f.Type, Terms: terms})
	default:
		count, err = s.q.CountPosts(ctx, terms)
	}
	if err != nil {
		return nil, 0, err
	}
	offset, limit := pageOffsetLimit(page, size, int(count))
	v := viewerID(viewer)
	var rows []database.ListPostsRow
	switch {
	case f.AuthorID != 0:
		r, e := s.q.ListPostsByAuthor(ctx, database.ListPostsByAuthorParams{
			ViewerID: v, PostType: f.Type, AuthorID: f.AuthorID, Terms: terms, PageSize: limit, PageOffset: offset,
		})
		err = e
		for _, item := range r {
			rows = append(rows, database.ListPostsRow(item))
		}
	case f.Type != "":
		r, e := s.q.ListPostsByType(ctx, database.ListPostsByTypeParams{
			ViewerID: v, PostType: f.Type, Terms: terms, PageSize: limit, PageOffset: offset,
		})
		err = e
		for _, item := range r {
			rows = append(rows, database.ListPostsRow(item))
		}
	default:
		rows, err = s.q.ListPosts(ctx, database.ListPostsParams{ViewerID: v, Terms: terms, PageSize: limit, PageOffset: offset})
	}
	if err != nil {
		return nil, 0, err
	}
	result := make([]Post, 0, len(rows))
	for _, row := range rows {
		t := threadFromRow(database.GetPostThreadRow(row))
		if err := s.postReferences(ctx, row.ID, &t.Post); err != nil {
			return nil, 0, err
		}
		result = append(result, t.Post)
	}
	return result, int(count), nil
}

func (s *Posts) Vote(ctx context.Context, user int64, post, comment string, value int) error {
	if value < -1 || value > 1 {
		return &ValidationError{Fields: []FieldError{{Field: "vote", Message: "Wähle eine gültige Bewertung."}}}
	}
	return withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		postID, err := resolveIntID(ctx, tx, "posts", post)
		if err != nil {
			return err
		}
		if err := postPermission(ctx, q, user, 0); err != nil {
			return err
		}
		if _, err := q.GetPost(ctx, postID); err != nil {
			return notFound(err)
		}
		if comment != "" {
			commentID, err := resolveIntID(ctx, tx, "comments", comment)
			if err != nil {
				return err
			}
			if _, err := q.GetCommentOwner(ctx, database.GetCommentOwnerParams{CommentID: commentID, PostID: postID}); err != nil {
				return notFound(err)
			}
			if value == 0 {
				return q.DeleteCommentVote(ctx, database.DeleteCommentVoteParams{CommentID: commentID, UserID: user})
			}
			return q.SetCommentVote(ctx, database.SetCommentVoteParams{CommentID: commentID, UserID: user, Vote: int64(value)})
		}
		if value == 0 {
			return q.DeletePostVote(ctx, database.DeletePostVoteParams{PostID: postID, UserID: user})
		}
		return q.SetPostVote(ctx, database.SetPostVoteParams{PostID: postID, UserID: user, Vote: int64(value)})
	})
}
