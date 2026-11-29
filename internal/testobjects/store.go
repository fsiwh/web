// Package testobjects provides an in-memory object fixture for model and HTTP tests.
package testobjects

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/fachschaftinformatik/web/storage"
)

type Store struct {
	mu      sync.Mutex
	objects map[string]object
}

type object struct {
	data []byte
	info storage.ObjectInfo
}

func New() *Store { return &Store{objects: make(map[string]object)} }

func (s *Store) Upload(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return fmt.Errorf("object %q: read %d bytes, want %d", key, len(data), size)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = object{data: data, info: storage.ObjectInfo{Size: size, ContentType: contentType}}
	return nil
}

func (s *Store) GetObject(ctx context.Context, key string) (*storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[key]
	if !ok {
		return nil, storage.ErrNotFound
	}
	return &storage.Object{ReadCloser: io.NopCloser(bytes.NewReader(obj.data)), Info: obj.info}, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objects)
}
