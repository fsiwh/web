package s3

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/config"
	"github.com/fachschaftinformatik/web/storage"
)

func testConfig(endpoint string) config.Config {
	return config.Config{
		S3Endpoint: strings.TrimPrefix(strings.TrimPrefix(endpoint, "http://"), "https://"),
		S3UseSSL:   strings.HasPrefix(endpoint, "https://"), S3Bucket: "test-bucket",
		S3AccessKey: "test-access", S3SecretKey: "test-secret", S3Region: "eu-central-1",
	}
}

func testClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	t.Cleanup(server.Close)
	cfg := testConfig(server.URL)
	c, err := NewClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestS3ObjectProtocol(t *testing.T) {
	t.Run("configuration", func(t *testing.T) {
		for name, change := range map[string]func(*config.Config){
			"empty endpoint":      func(c *config.Config) { c.S3Endpoint = "" },
			"endpoint path":       func(c *config.Config) { c.S3Endpoint += "/objects" },
			"endpoint query":      func(c *config.Config) { c.S3Endpoint += "?region=test" },
			"endpoint user info":  func(c *config.Config) { c.S3Endpoint = "user:fixture@" + c.S3Endpoint },
			"non-bucket selector": func(c *config.Config) { c.S3Bucket = "test-bucket/objects" },
			"missing access key":  func(c *config.Config) { c.S3AccessKey = "" },
			"missing secret key":  func(c *config.Config) { c.S3SecretKey = "" },
		} {
			t.Run(name, func(t *testing.T) {
				cfg := testConfig("127.0.0.1:9000")
				change(&cfg)
				if _, err := NewClient(&cfg); err == nil || strings.Contains(err.Error(), "fixture") {
					t.Fatalf("expected a safe configuration error, got %v", err)
				}
			})
		}
	})

	t.Run("invalid keys stay local", func(t *testing.T) {
		c := testClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected storage request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		})))
		for _, key := range []string{"", "folder//note", "folder/./note", "folder/../note", "folder/", "folder/note\x00", `folder\note`, string([]byte{0xff}), strings.Repeat("é", 513)} {
			if obj, err := c.GetObject(t.Context(), key); err == nil {
				obj.Close()
				t.Errorf("GET accepted invalid key %q", key)
			}
			if err := c.Delete(t.Context(), key); err == nil {
				t.Errorf("DELETE accepted invalid key %q", key)
			}
			if err := c.Upload(t.Context(), key, strings.NewReader("x"), 1, "text/plain"); err == nil {
				t.Errorf("upload accepted invalid key %q", key)
			}
		}
	})

	t.Run("path style and metadata", func(t *testing.T) {
		const key = "folder/café + 50% #1?.txt"
		modified := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
		var gets, puts, deletes atomic.Int32
		c := testClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The SDK adds an operation marker independently of the object key.
			query := r.URL.Query()
			query.Del("x-id")
			if r.URL.Path != "/test-bucket/"+key || len(query) != 0 {
				t.Errorf("unexpected object target: %s", r.URL)
			}
			if !strings.Contains(r.Header.Get("Authorization"), "/eu-central-1/s3/aws4_request") {
				t.Error("missing regional signature")
			}
			switch r.Method {
			case http.MethodGet:
				gets.Add(1)
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("ETag", `"fixture"`)
				w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
				fmt.Fprint(w, "hello")
			case http.MethodDelete:
				deletes.Add(1)
				w.WriteHeader(http.StatusNoContent)
			case http.MethodPut:
				puts.Add(1)
				for name := range r.Header {
					name = strings.ToLower(name)
					if name == "x-amz-acl" || strings.HasPrefix(name, "x-amz-grant-") {
						t.Errorf("unexpected access-control header: %s", name)
					}
				}
			default:
				t.Errorf("unexpected method: %s", r.Method)
				w.WriteHeader(http.StatusBadRequest)
			}
		})))
		if err := c.Upload(t.Context(), key, strings.NewReader("hello"), 5, "text/plain"); err != nil {
			t.Fatal(err)
		}
		obj, err := c.GetObject(t.Context(), key)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(obj)
		if err := errors.Join(err, obj.Close()); err != nil {
			t.Fatal(err)
		}
		want := storage.ObjectInfo{ContentType: "text/plain", Size: 5, ETag: `"fixture"`, Modified: modified}
		got := obj.Info
		if string(body) != "hello" || got.ContentType != want.ContentType || got.Size != want.Size || got.ETag != want.ETag || !got.Modified.Equal(want.Modified) {
			t.Fatalf("unexpected object: %q, %+v", body, got)
		}
		if err := c.Delete(t.Context(), key); err != nil {
			t.Fatal(err)
		}
		if gets.Load() != 1 || puts.Load() != 1 || deletes.Load() != 1 {
			t.Fatalf("got %d GETs, %d PUTs and %d DELETEs", gets.Load(), puts.Load(), deletes.Load())
		}
	})

	t.Run("missing and denied", func(t *testing.T) {
		c := testClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/test-bucket/missing":
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `<Error><Code>NoSuchKey</Code></Error>`)
			case "/test-bucket/missing-without-body":
				w.WriteHeader(http.StatusNotFound)
			default:
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `<Error><Code>AccessDenied</Code></Error>`)
			}
		})))
		for _, key := range []string{"missing", "missing-without-body", "denied"} {
			if obj, err := c.GetObject(t.Context(), key); err == nil || errors.Is(err, storage.ErrNotFound) != (key != "denied") {
				if obj != nil {
					obj.Close()
				}
				t.Errorf("GET %q: unexpected error %v", key, err)
			}
		}
		if err := c.Delete(t.Context(), "denied"); !hasCode(err, "AccessDenied") {
			t.Errorf("DELETE: expected denied, got %v", err)
		}
	})

	t.Run("bucket check does not retry or provision", func(t *testing.T) {
		var requests atomic.Int32
		c := testClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.Method != http.MethodHead || r.URL.Path != "/test-bucket" {
				t.Errorf("unexpected bucket request: %s %s", r.Method, r.URL)
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		})))
		if err := c.CheckBucket(t.Context()); err == nil || requests.Load() != 1 {
			t.Fatalf("expected one failed HEAD, got %d requests and %v", requests.Load(), err)
		}
	})

	t.Run("redirect is not followed", func(t *testing.T) {
		dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("redirect destination received a storage request")
			w.WriteHeader(http.StatusBadRequest)
		}))
		t.Cleanup(dst.Close)
		c := testClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", dst.URL+"/object")
			w.WriteHeader(http.StatusTemporaryRedirect)
		})))
		if obj, err := c.GetObject(t.Context(), "object"); err == nil {
			obj.Close()
			t.Error("redirect accepted on GET")
		}
		if err := c.Upload(t.Context(), "object", strings.NewReader("data"), 4, "text/plain"); err == nil {
			t.Error("redirect accepted on PUT")
		}
	})

	t.Run("untrusted TLS fails", func(t *testing.T) {
		c := testClient(t, httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("untrusted TLS origin received a storage request")
		})))
		var untrusted x509.UnknownAuthorityError
		if obj, err := c.GetObject(t.Context(), "object"); !errors.As(err, &untrusted) {
			if obj != nil {
				obj.Close()
			}
			t.Fatalf("expected an untrusted certificate error, got %v", err)
		}
	})
}

type failedReader struct{ err error }

func (r failedReader) Read([]byte) (int, error) { return 0, r.err }

func TestS3UploadSizeAndCompletion(t *testing.T) {
	t.Run("single PUT", func(t *testing.T) {
		readErr := errors.New("fixture read failed")
		for _, tc := range []struct {
			name, body string
			size       int64
			fail       bool
			cause      error
		}{
			{name: "exact", body: "hello", size: 5},
			{name: "empty"},
			{name: "negative", body: "x", size: -1, fail: true},
			{name: "short", body: "x", size: 2, fail: true, cause: io.ErrUnexpectedEOF},
			{name: "surplus", body: "xy", size: 1, fail: true},
			{name: "nonempty at zero", body: "x", fail: true},
			{name: "reader failure", body: "x", size: 2, fail: true, cause: readErr},
			{name: "cancelled", body: "x", size: 1, fail: true, cause: context.Canceled},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var puts atomic.Int32
				c := testClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					puts.Add(1)
					body, err := io.ReadAll(r.Body)
					if err != nil || r.Method != http.MethodPut || r.URL.Path != "/test-bucket/object" || r.Header.Get("Content-Type") != "text/plain" || r.ContentLength != tc.size || string(body) != tc.body {
						t.Errorf("unexpected PUT: %s %s, length %d, body %q, error %v", r.Method, r.URL, r.ContentLength, body, err)
					}
					w.Header().Set("ETag", `"fixture"`)
				})))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var body io.Reader = strings.NewReader(tc.body)
				if tc.cause == readErr {
					body = io.MultiReader(body, failedReader{readErr})
				}
				if tc.cause == context.Canceled {
					cancel()
				}
				err := c.Upload(ctx, "object", body, tc.size, "text/plain")
				if tc.fail {
					if err == nil || (tc.cause != nil && !errors.Is(err, tc.cause)) || puts.Load() != 0 {
						t.Fatalf("expected failure before PUT, got %v and %d requests", err, puts.Load())
					}
				} else if err != nil || puts.Load() != 1 {
					t.Fatalf("expected one successful PUT, got %v and %d requests", err, puts.Load())
				}
			})
		}
	})

	t.Run("multipart", func(t *testing.T) {
		// Exercise the pinned SDK's default threshold without overriding the client.
		const threshold = 16 << 20
		data := strings.Repeat("x", threshold+1)
		for _, tc := range []struct {
			name                     string
			length, size             int64
			denyPart, failCompletion bool
			denyAbort                bool
			wantComplete, wantAbort  bool
		}{
			{name: "exact threshold", length: threshold, size: threshold, wantComplete: true},
			{name: "short final part", length: threshold + 1, size: threshold + 1, wantComplete: true},
			{name: "short stream", length: threshold, size: threshold + 1, wantAbort: true},
			{name: "surplus byte", length: threshold + 1, size: threshold, wantAbort: true},
			{name: "abort denied", length: threshold, size: threshold + 1, denyAbort: true, wantAbort: true},
			{name: "part denied", length: threshold, size: threshold, denyPart: true, wantAbort: true},
			{name: "embedded completion error", length: threshold, size: threshold, failCompletion: true, wantComplete: true, wantAbort: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var started, completed, aborted atomic.Int32
				var bytesSent atomic.Int64
				c := testClient(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					q := r.URL.Query()
					if r.URL.Path != "/test-bucket/object" {
						t.Errorf("unexpected multipart target: %s", r.URL)
					}
					switch {
					case r.Method == http.MethodPost && q.Has("uploads"):
						started.Add(1)
						fmt.Fprint(w, `<InitiateMultipartUploadResult><UploadId>fixture</UploadId></InitiateMultipartUploadResult>`)
					case r.Method == http.MethodPut && q.Get("uploadId") == "fixture" && q.Has("partNumber"):
						n, err := io.Copy(io.Discard, r.Body)
						if err != nil {
							t.Errorf("reading part: %v", err)
						}
						bytesSent.Add(n)
						if tc.denyPart {
							w.WriteHeader(http.StatusForbidden)
							fmt.Fprint(w, `<Error><Code>AccessDenied</Code></Error>`)
							return
						}
						w.Header().Set("ETag", `"part"`)
					case r.Method == http.MethodPost && q.Get("uploadId") == "fixture":
						completed.Add(1)
						if r.Header.Get("X-Amz-Mp-Object-Size") != strconv.FormatInt(tc.size, 10) || bytesSent.Load() != tc.length {
							t.Errorf("unexpected completion: declared %q, uploaded %d", r.Header.Get("X-Amz-Mp-Object-Size"), bytesSent.Load())
						}
						if tc.failCompletion {
							fmt.Fprint(w, `<Error><Code>InternalError</Code></Error>`)
							return
						}
						fmt.Fprint(w, `<CompleteMultipartUploadResult><ETag>"complete"</ETag></CompleteMultipartUploadResult>`)
					case r.Method == http.MethodDelete && q.Get("uploadId") == "fixture":
						aborted.Add(1)
						if tc.denyAbort {
							w.WriteHeader(http.StatusForbidden)
							fmt.Fprint(w, `<Error><Code>AccessDenied</Code></Error>`)
							return
						}
						w.WriteHeader(http.StatusNoContent)
					default:
						t.Errorf("unexpected multipart request: %s %s", r.Method, r.URL)
						w.WriteHeader(http.StatusBadRequest)
					}
				})))
				err := c.Upload(t.Context(), "object", strings.NewReader(data[:tc.length]), tc.size, "application/octet-stream")
				if (err != nil) != tc.wantAbort || started.Load() != 1 || (completed.Load() > 0) != tc.wantComplete || (aborted.Load() > 0) != tc.wantAbort {
					t.Fatalf("upload result %v; initiated %d, completed %d, aborted %d", err, started.Load(), completed.Load(), aborted.Load())
				}
				if tc.denyAbort && (!errors.Is(err, io.ErrUnexpectedEOF) || !hasCode(err, "AccessDenied")) {
					t.Fatalf("expected both the read and abort failures, got %v", err)
				}
			})
		}
	})
}
