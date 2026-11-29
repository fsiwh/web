package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

var ErrNotFound = errors.New("blob object not found")

type ObjectInfo struct {
	ContentType string
	Size        int64
	ETag        string
	Modified    time.Time
}

type Object struct {
	io.ReadCloser
	Info ObjectInfo
}

type Provider interface {
	Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error
	GetObject(ctx context.Context, key string) (*Object, error)
	Delete(ctx context.Context, key string) error
}

// Keep deleted bytes for snapshot recovery; see .github/release/README.md.
func RetainObjects(provider Provider) Provider { return retainingProvider{provider} }

type retainingProvider struct{ Provider }

func (retainingProvider) Delete(ctx context.Context, _ string) error { return ctx.Err() }
