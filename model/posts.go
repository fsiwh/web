package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	InternalID, AuthorPublicID             string
	AuthorID                               int64
	AuthorPublic                           bool
	ID, Title, Body, Author, Created, Type string
	BodyFormat                             string
	Comments                               int
	Votes, UserVote                        int
	Tags                                   []string
}

type PostFilter struct {
	Query, Type string
	AuthorID    int64
}

type Comment struct {
	InternalID, AuthorPublicID string
	AuthorPublic               bool
	Votes, UserVote            int
	AuthorID                   int64
	CanEdit                    bool
	ID                         string
	Author                     string `json:"user_name"`
	Text                       string
	Created                    string `json:"created_at"`
	Updated                    string `json:"updated_at"`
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

type Posts struct {
	db *sql.DB
	q  *database.Queries
}

func NewPosts(db *sql.DB) *Posts { return &Posts{db: db, q: database.New(db)} }

func postPermission(ctx context.Context, q *database.Queries, user, owner int64) error {
	role, err := q.GetPostWriterRole(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if owner != 0 && owner != user && role != "admin" && role != "editor" {
		return ErrForbidden
	}
	return nil
}

func (s *Posts) CanWrite(ctx context.Context, user, owner int64, _ bool) error {
	return postPermission(ctx, s.q, user, owner)
}

func threadFromRow(row database.GetDiscussionThreadRow) Thread {
	t := Thread{
		Post: Post{
			InternalID: strconv.FormatInt(row.ID, 10), Title: row.Title, Body: row.Body, BodyFormat: row.BodyFormat,
			AuthorID: row.UserID, Author: row.Author, AuthorPublic: row.AuthorPublic != 0, Created: row.CreatedAt,
			Type: row.Type, Comments: int(row.Comments), Votes: int(row.Votes), UserVote: int(row.UserVote),
		},
		Updated: row.UpdatedAt, EventDate: row.EventDate, Location: row.Location,
	}
	if t.BodyFormat == "html" {
		t.Body = content.SanitizeRichText(t.Body)
	}
	return t
}

func (s *Posts) postReferences(ctx context.Context, id int64, t *Post) error {
	var err error
	t.ID, err = publicid.Lookup(ctx, s.db, "posts", t.InternalID)
	if err != nil {
		return err
	}
	t.AuthorPublicID, err = publicid.Lookup(ctx, s.db, "users", strconv.FormatInt(t.AuthorID, 10))
	if err != nil {
		return err
	}
	t.Tags, err = s.q.ListDiscussionPostTags(ctx, id)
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
	row, err := s.q.GetDiscussionThread(ctx, database.GetDiscussionThreadParams{ViewerID: viewerID(viewer), PostID: postID})
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, 0, ErrNotFound
	}
	if err != nil {
		return Thread{}, 0, err
	}
	t := threadFromRow(row)
	if err = s.postReferences(ctx, postID, &t.Post); err != nil {
		return t, 0, err
	}
	total := t.Comments
	page = max(1, min(page, max(1, (total+19)/20)))
	rows, err := s.q.ListDiscussionComments(ctx, database.ListDiscussionCommentsParams{
		ViewerID: viewerID(viewer), PostID: postID, PageOffset: int64((page - 1) * 20),
	})
	if err != nil {
		return t, 0, err
	}
	for _, row := range rows {
		c := Comment{
			InternalID: strconv.FormatInt(row.ID, 10), AuthorID: row.UserID, Author: row.Author, Text: row.Text,
			Created: row.CreatedAt, Updated: row.UpdatedAt, Votes: int(row.Votes), UserVote: int(row.UserVote), AuthorPublic: row.AuthorPublic != 0,
		}
		c.ID, err = publicid.Lookup(ctx, s.db, "comments", c.InternalID)
		if err != nil {
			return t, 0, err
		}
		c.AuthorPublicID, err = publicid.Lookup(ctx, s.db, "users", strconv.FormatInt(c.AuthorID, 10))
		if err != nil {
			return t, 0, err
		}
		t.Replies = append(t.Replies, c)
	}
	return t, total, nil
}

func (s *Posts) Save(ctx context.Context, user int64, post string, d PostDraft, rich string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	var postID int64
	var existing database.GetDiscussionPostRow
	if post != "" {
		postID, err = resolveIntID(ctx, tx, "posts", post)
		if err != nil {
			return "", err
		}
		if existing, err = q.GetDiscussionPost(ctx, postID); errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		} else if err != nil {
			return "", err
		}
	}
	if err = postPermission(ctx, q, user, existing.UserID); err != nil {
		return "", err
	}
	if d.Type == "event" || existing.Type == "event" {
		return "", &ValidationError{Fields: []FieldError{{Field: "body", Message: "Veranstaltungen werden im Veranstaltungsbereich verwaltet."}}}
	}
	if d.Type == "news" || existing.Type == "news" {
		if err := editorialPermission(ctx, q, user); err != nil {
			return "", err
		}
	}
	d.Title = strings.TrimSpace(d.Title)
	body, format := d.Body, "plain"
	if rich != "" {
		body = content.SanitizeRichText(rich)
		format = "html"
		d.Body = content.RichTextVisible(body)
	}
	if fields := d.Validate(); len(fields) > 0 {
		return "", &ValidationError{Fields: fields}
	}
	location := strings.TrimSpace(d.Location)
	if post == "" {
		postID, err = publicid.NextInteger(ctx, tx, "posts")
		if err != nil {
			return "", err
		}
		err = q.CreateDiscussionPost(ctx, database.CreateDiscussionPostParams{
			ID: postID, Title: d.Title, Body: body, BodyFormat: format, UserID: user, Type: d.Type, Location: &location,
		})
		if err == nil {
			err = q.AddDiscussionActivity(ctx, database.AddDiscussionActivityParams{
				UserID: user, Type: "POST_CREATED", TargetID: strconv.FormatInt(postID, 10), TargetName: &d.Title,
			})
		}
	} else {
		err = q.UpdateDiscussionPost(ctx, database.UpdateDiscussionPostParams{
			ID: postID, Title: d.Title, Body: body, BodyFormat: format, Type: d.Type, Location: &location,
		})
	}
	if err != nil {
		return "", err
	}
	if err = q.ClearDiscussionPostTags(ctx, postID); err != nil {
		return "", err
	}
	for _, tag := range strings.Split(d.Tags, ",") {
		tag = strings.TrimSpace(tag)
		if tag != "" {
			if err = q.AddDiscussionPostTag(ctx, database.AddDiscussionPostTagParams{PostID: postID, Tag: tag}); err != nil {
				return "", err
			}
		}
	}
	ref, err := publicid.Ensure(ctx, tx, "posts", strconv.FormatInt(postID, 10))
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	eventName := "content.discussion_saved"
	if d.Type == "news" {
		eventName = "content.news_saved"
	}
	audit.Content(ctx, eventName, d.Title, urls.Post(ref))
	return ref, nil
}

func (s *Posts) SaveComment(ctx context.Context, user int64, post, comment, text string) (string, error) {
	edited := comment != ""
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	postID, err := resolveIntID(ctx, tx, "posts", post)
	if err != nil {
		return "", err
	}
	var commentID int64
	if edited {
		commentID, err = resolveIntID(ctx, tx, "comments", comment)
		if err != nil {
			return "", err
		}
	}
	existing, err := q.GetDiscussionPost(ctx, postID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	} else if err != nil {
		return "", err
	}
	var owner int64
	if edited {
		owner, err = q.GetDiscussionCommentOwner(ctx, database.GetDiscussionCommentOwnerParams{CommentID: commentID, PostID: postID})
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		} else if err != nil {
			return "", err
		}
	}
	if err = postPermission(ctx, q, user, owner); err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)
	if n := utf8.RuneCountInString(text); n < 1 || n > 10000 {
		return "", &ValidationError{Fields: []FieldError{{Field: "text", Message: "Der Kommentar muss zwischen 1 und 10.000 Zeichen lang sein."}}}
	}
	if !edited {
		commentID, err = publicid.NextInteger(ctx, tx, "comments")
		if err != nil {
			return "", err
		}
		err = q.CreateDiscussionComment(ctx, database.CreateDiscussionCommentParams{ID: commentID, PostID: postID, UserID: user, Text: text})
		if err == nil {
			err = q.AddDiscussionActivity(ctx, database.AddDiscussionActivityParams{
				UserID: user, Type: "COMMENT_ADDED", TargetID: strconv.FormatInt(postID, 10), TargetName: &existing.Title,
			})
		}
	} else {
		err = q.UpdateDiscussionComment(ctx, database.UpdateDiscussionCommentParams{Text: text, ID: commentID, PostID: postID})
	}
	if err != nil {
		return "", err
	}
	ref, err := publicid.Ensure(ctx, tx, "comments", strconv.FormatInt(commentID, 10))
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if edited {
		postRef, err := publicid.Lookup(ctx, s.db, "posts", strconv.FormatInt(postID, 10))
		if err == nil {
			audit.Content(ctx, "content.comment_edited", existing.Title, urls.Post(postRef))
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
	before, err := s.q.CountPrecedingDiscussionComments(ctx, database.CountPrecedingDiscussionCommentsParams{CommentID: commentID, PostID: postID})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return int(before)/20 + 1, err
}

func (s *Posts) FindPage(ctx context.Context, f PostFilter, page, size int, viewer ...int64) ([]Post, int, error) {
	size = min(100, max(1, size))
	terms, _ := json.Marshal(strings.Fields(strings.ToLower(f.Query)))
	var count int64
	var err error
	switch {
	case f.AuthorID != 0:
		count, err = s.q.CountDiscussionPostsByAuthor(ctx, database.CountDiscussionPostsByAuthorParams{PostType: f.Type, AuthorID: f.AuthorID, Terms: string(terms)})
	case f.Type != "":
		count, err = s.q.CountDiscussionPostsByType(ctx, database.CountDiscussionPostsByTypeParams{PostType: f.Type, Terms: string(terms)})
	default:
		count, err = s.q.CountDiscussionPosts(ctx, string(terms))
	}
	if err != nil {
		return nil, 0, err
	}
	total := int(count)
	page = max(1, min(page, max(1, (total+size-1)/size)))
	rows, err := s.listPosts(ctx, f, database.ListDiscussionPostsParams{
		ViewerID: viewerID(viewer), Terms: string(terms),
		PageSize: int64(size), PageOffset: int64((page - 1) * size),
	})
	if err != nil {
		return nil, 0, err
	}
	result := make([]Post, 0, len(rows))
	for _, row := range rows {
		t := threadFromRow(database.GetDiscussionThreadRow(row))
		if err := s.postReferences(ctx, row.ID, &t.Post); err != nil {
			return nil, 0, err
		}
		result = append(result, t.Post)
	}
	return result, total, nil
}

func (s *Posts) listPosts(ctx context.Context, f PostFilter, p database.ListDiscussionPostsParams) ([]database.ListDiscussionPostsRow, error) {
	var result []database.ListDiscussionPostsRow
	switch {
	case f.AuthorID != 0:
		rows, err := s.q.ListDiscussionPostsByAuthor(ctx, database.ListDiscussionPostsByAuthorParams{
			ViewerID: p.ViewerID, PostType: f.Type, AuthorID: f.AuthorID, Terms: p.Terms, PageSize: p.PageSize, PageOffset: p.PageOffset,
		})
		for _, row := range rows {
			result = append(result, database.ListDiscussionPostsRow(row))
		}
		return result, err
	case f.Type != "":
		rows, err := s.q.ListDiscussionPostsByType(ctx, database.ListDiscussionPostsByTypeParams{
			ViewerID: p.ViewerID, PostType: f.Type, Terms: p.Terms, PageSize: p.PageSize, PageOffset: p.PageOffset,
		})
		for _, row := range rows {
			result = append(result, database.ListDiscussionPostsRow(row))
		}
		return result, err
	default:
		return s.q.ListDiscussionPosts(ctx, p)
	}
}

type PostDraft struct {
	Title, Body, Type, Tags, Date, Time, Location string
}

func (d PostDraft) Validate() []FieldError {
	errors := content.ValidateText(d.Title, d.Body)
	switch d.Type {
	case "discussion", "news", "event":
	default:
		errors = append(errors, FieldError{Field: "type", Message: "Wähle eine Beitragsart aus."})
	}
	if d.Type == "event" {
		errors = append(errors, content.ValidateSchedule(d.Date, d.Time)...)
	}
	return errors
}

func editorialPermission(ctx context.Context, q *database.Queries, user int64) error {
	_, err := q.GetEditorialRole(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func (s *Posts) CanPublish(ctx context.Context, user int64) error {
	return editorialPermission(ctx, s.q, user)
}

func viewerID(viewer []int64) int64 {
	if len(viewer) > 0 {
		return viewer[0]
	}
	return 0
}

func (s *Posts) Vote(ctx context.Context, user int64, post, comment string, value int) error {
	if value < -1 || value > 1 {
		return &ValidationError{Fields: []FieldError{{Field: "vote", Message: "Wähle eine gültige Bewertung."}}}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	postID, err := resolveIntID(ctx, tx, "posts", post)
	if err != nil {
		return err
	}
	var commentID int64
	if comment != "" {
		commentID, err = resolveIntID(ctx, tx, "comments", comment)
		if err != nil {
			return err
		}
	}
	if err := postPermission(ctx, q, user, 0); err != nil {
		return err
	}
	_, err = q.GetDiscussionPost(ctx, postID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if comment != "" {
		_, err = q.GetDiscussionCommentOwner(ctx, database.GetDiscussionCommentOwnerParams{CommentID: commentID, PostID: postID})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if value == 0 {
			err = q.DeleteDiscussionCommentVote(ctx, database.DeleteDiscussionCommentVoteParams{CommentID: commentID, UserID: user})
		} else {
			err = q.SetDiscussionCommentVote(ctx, database.SetDiscussionCommentVoteParams{CommentID: commentID, UserID: user, Vote: int64(value)})
		}
	} else if value == 0 {
		err = q.DeleteDiscussionVote(ctx, database.DeleteDiscussionVoteParams{PostID: postID, UserID: user})
	} else {
		err = q.SetDiscussionVote(ctx, database.SetDiscussionVoteParams{PostID: postID, UserID: user, Vote: int64(value)})
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
