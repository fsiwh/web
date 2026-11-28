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
	EnsureBucket(ctx context.Context) error
	Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error
	GetObject(ctx context.Context, key string) (*Object, error)
	Delete(ctx context.Context, key string) error
	CopyObject(ctx context.Context, srcKey, dstKey string) error
}

// RetainObjects makes application deletes logical only. SQLite owns visibility;
// an older snapshot can still refer to a key absent from the live catalog.
// Physical deletion is an operator task that must account for retained snapshots.
func RetainObjects(provider Provider) Provider { return retainingProvider{provider} }

type retainingProvider struct{ Provider }

func (retainingProvider) Delete(ctx context.Context, _ string) error { return ctx.Err() }
