package model

import (
	"context"
	"database/sql"
	"errors"

	"github.com/fachschaftinformatik/web/internal/database"
)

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
