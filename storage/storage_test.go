package storage_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/storage"
)

func TestRetainedObjectsAndKeys(t *testing.T) {
	t.Run("DeleteRetainsBytes", func(t *testing.T) {
		store := &blob{data: "retained PDF"}
		p := storage.RetainObjects(store)
		if err := p.Delete(t.Context(), "exam"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.Delete(ctx, "exam"); !errors.Is(err, context.Canceled) {
			t.Fatalf("delete with cancelled context: %v", err)
		}
		obj, err := p.GetObject(t.Context(), "exam")
		if err != nil {
			t.Fatal(err)
		}
		defer obj.Close()
		data, err := io.ReadAll(obj)
		if err != nil || string(data) != "retained PDF" {
			t.Fatalf("retained object = %q, %v", data, err)
		}
	})
	t.Run("PersistedLayouts", func(t *testing.T) {
		for _, tt := range []struct{ name, got, want string }{
			{"AvatarSource", storage.AvatarSourceKey("42"), "avatars/42/source"},
			{"AvatarPreview", storage.AvatarPreviewKey("42", 200), "avatars/42/p/200.jpg"},
			{"AlbumSource", storage.AlbumCoverSourceKey("42"), "events/42/cover/source"},
			{"AlbumPreview", storage.AlbumCoverPreviewKey("42", 200), "events/42/cover/p/200.jpg"},
			{"MediaSource", storage.MediaSourceKey("42"), "media/42/source"},
			{"MediaPreview", storage.MediaPreviewKey("42", 200), "media/42/p/200.jpg"},
			{"ExamSource", storage.ExamSourceKey("42"), "archive/42/source.pdf"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if tt.got != tt.want {
					t.Errorf("key = %q, want %q", tt.got, tt.want)
				}
			})
		}
	})
	t.Run("TokenFormat", func(t *testing.T) {
		if !storage.ValidObjectToken(storage.NewObjectToken()) {
			t.Fatal("new token does not match the persisted format")
		}
		for _, token := range []string{"", strings.Repeat("a", 26), strings.Repeat("0", 26), strings.Repeat("A", 27)} {
			if storage.ValidObjectToken(token) {
				t.Errorf("accepted noncanonical token %q", token)
			}
		}
	})
}

type blob struct {
	data string
}

func (*blob) Upload(context.Context, string, io.Reader, int64, string) error {
	return errors.New("unexpected upload")
}

func (b *blob) GetObject(context.Context, string) (*storage.Object, error) {
	if b.data == "" {
		return nil, storage.ErrNotFound
	}
	return &storage.Object{ReadCloser: io.NopCloser(strings.NewReader(b.data))}, nil
}

func (b *blob) Delete(context.Context, string) error {
	b.data = ""
	return nil
}
