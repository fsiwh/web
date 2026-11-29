package disk

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/storage"
)

func TestDiskStoreRootBoundary(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "objects")
	s := openStore(t, root)
	ctx := t.Context()
	key := storage.ExamSourceKey("1")
	const body = "document"
	for _, data := range []string{"draft", body} {
		if err := s.Upload(ctx, key, strings.NewReader(data), int64(len(data)), "application/pdf"); err != nil {
			t.Fatalf("Upload(%q): %v", key, err)
		}
		checkObject(t, s, key, data)
	}

	sibling := filepath.Join(dir, "fixtures")
	if err := os.Mkdir(sibling, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sibling, "sample.txt")
	const sample = "fixture"
	if err := os.WriteFile(file, []byte(sample), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		key  string
	}{
		{"absolute", file},
		{"parent", "../fixtures/sample.txt"},
		{"symlink", "fixtures-link/sample.txt"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "symlink" {
				if err := os.Symlink("../fixtures", filepath.Join(root, "fixtures-link")); err != nil {
					t.Fatal(err)
				}
			}
			obj, err := s.GetObject(ctx, tt.key)
			if obj != nil {
				obj.Close()
			}
			if obj != nil || err == nil || errors.Is(err, storage.ErrNotFound) {
				t.Errorf("GetObject(%q) = (%v, %v), want boundary error and no object", tt.key, obj, err)
			}
			if err := s.Upload(ctx, tt.key, strings.NewReader(body), int64(len(body)), "text/plain"); err == nil {
				t.Errorf("Upload(%q) succeeded outside the root", tt.key)
			}
			if err := s.Delete(ctx, tt.key); err == nil {
				t.Errorf("Delete(%q) succeeded outside the root", tt.key)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != sample {
				t.Errorf("sibling fixture = (%q, %v), want (%q, nil)", got, err, sample)
			}
		})
	}

	for range 2 {
		if err := s.Delete(ctx, key); err != nil {
			t.Fatalf("Delete(%q): %v", key, err)
		}
	}
	obj, err := s.GetObject(ctx, key)
	if obj != nil {
		obj.Close()
	}
	if obj != nil || !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("GetObject(%q) after delete = (%v, %v), want (nil, ErrNotFound)", key, obj, err)
	}
}

func TestDiskWriteBeforeRenameFailure(t *testing.T) {
	const key = "documents/sample.txt"
	const old = "original"
	const data = "replacement"
	const size = int64(len(data))
	errRead := errors.New("input failed")
	for _, tt := range []struct {
		name string
		size int64
		want error
	}{
		{name: "short input", size: size + 1},
		{name: "long input", size: size - 1},
		{name: "read error", size: size, want: errRead},
		{name: "canceled at EOF", size: size, want: context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			s := openStore(t, root)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err := s.Upload(ctx, key, strings.NewReader(old), int64(len(old)), "text/plain"); err != nil {
				t.Fatalf("seed object: %v", err)
			}
			var in io.Reader = strings.NewReader(data)
			switch tt.want {
			case errRead:
				in = io.MultiReader(in, readFunc(func([]byte) (int, error) { return 0, errRead }))
			case context.Canceled:
				// Let the copy finish normally, then require Upload to honor
				// cancellation before publishing the completed temporary file.
				in = io.MultiReader(in, readFunc(func([]byte) (int, error) {
					cancel()
					return 0, io.EOF
				}))
			}
			err := s.Upload(ctx, key, in, tt.size, "text/plain")
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("Upload(%q) = %v, want %v", key, err, tt.want)
			} else if tt.want == nil && err == nil {
				t.Errorf("Upload(%q) succeeded with a mismatched size", key)
			}
			checkObject(t, s, key, old)
			entries, err := os.ReadDir(filepath.Join(root, filepath.Dir(key)))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() != filepath.Base(key) {
					t.Errorf("failed upload left an extra entry: %q", entry.Name())
				}
			}
		})
	}
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func openStore(t *testing.T, root string) *Store {
	t.Helper()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func checkObject(t *testing.T, s *Store, key, want string) {
	t.Helper()
	obj, err := s.GetObject(t.Context(), key)
	if err != nil {
		t.Fatalf("GetObject(%q): %v", key, err)
	}
	defer obj.Close()
	got, err := io.ReadAll(obj)
	if err != nil || string(got) != want {
		t.Errorf("read %q = (%q, %v), want (%q, nil)", key, got, err, want)
	}
	if obj.Info.Size != int64(len(want)) {
		t.Errorf("size of %q = %d, want %d", key, obj.Info.Size, len(want))
	}
}
