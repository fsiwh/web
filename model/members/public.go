package members

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/model/users"
)

var ErrForbidden = errors.New("public profiles require an active verified editor")

func (s *Store) SavePublicName(ctx context.Context, actor int64, id, name string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := database.New(s.db)
	if _, err := q.GetEditorialRole(ctx, actor); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrForbidden
	} else if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if message := users.NameError(name); message != "" {
		return map[string]string{"name": message}, nil
	}
	count, err := q.SetMemberPublicName(ctx, database.SetMemberPublicNameParams{ID: id, Name: name})
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, sql.ErrNoRows
	}
	return nil, s.refresh(ctx)
}
