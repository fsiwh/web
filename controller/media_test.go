package controller

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/model/media"
	"github.com/fachschaftinformatik/web/storage"
)

type mediaBlob struct {
	storage.Provider
	stream bool
}

type seekablePhoto struct{ *strings.Reader }

func (seekablePhoto) Close() error { return nil }

func (s *mediaBlob) GetObject(_ context.Context, key string) (*storage.Object, error) {
	switch key {
	case "media/101/p/400.jpg", "media/101/source", "events/10/cover/p/400.jpg":
	default:
		return nil, storage.ErrNotFound
	}
	var reader io.ReadCloser = seekablePhoto{strings.NewReader("image bytes")}
	if s.stream {
		reader = io.NopCloser(strings.NewReader("image bytes"))
	}
	return &storage.Object{ReadCloser: reader, Info: storage.ObjectInfo{
		Size: 11, ContentType: "application/octet-stream", ETag: `"photo-v1"`,
		Modified: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC),
	}}, nil
}

func liveMediaHandler(t *testing.T, objects storage.Provider) (*Handler, *sql.DB) {
	t.Helper()
	c, db := testApplication(t)
	_, err := db.Exec(`
INSERT INTO events (id,title,created_at,deleted_at) VALUES (10,'Live Album','2026-01-01T00:00:00Z',NULL),(20,'Other Album','2025-01-01T00:00:00Z',NULL),(30,'Deleted Album','2027-01-01T00:00:00Z','2027-02-01T00:00:00Z');
INSERT INTO media(id,event_id,user_id,title,description,access_key,mime_type,nbytes,created_at,deleted_at) VALUES (101,10,900,'Live Title','Real alt','101','image/jpeg',11,'2026-01-01T00:00:00Z',NULL),(102,10,900,'Hidden','Hidden','102','image/jpeg',11,'2026-01-01T00:00:00Z','2026-02-01T00:00:00Z'),(103,30,900,'Hidden','Hidden','103','image/jpeg',11,'2026-01-01T00:00:00Z',NULL),(104,10,900,'Unsafe','Unsafe','104','image/svg+xml',11,'2026-01-01T00:00:00Z',NULL);
UPDATE events SET cover_path='events/' || id || '/cover/source' WHERE id IN (10,30);`)
	if err != nil {
		t.Fatal(err)
	}
	c.media = media.NewService(db, objects)
	return c, db
}

func TestLiveMediaPaginationAndViewer(t *testing.T) {
	c, db := liveMediaHandler(t, nil)
	for id := 110; id < 180; id++ {
		if _, err := db.Exec(`INSERT INTO media(id,event_id,user_id,title,access_key,mime_type,nbytes,created_at,homepage_visible) VALUES (?,10,900,?,?,'image/jpeg',11,'2025-01-01T00:00:00Z',1)`, id, "Bild "+strconv.Itoa(id), strconv.Itoa(id)); err != nil {
			t.Fatal(err)
		}
	}
	seedPublicRefs(t, db)
	album := "/media/albums/" + publicRef(t, db, "albums", "10")
	image := publicRef(t, db, "media", "115")
	for _, tc := range []struct {
		path string
		code int
		want string
	}{
		{"/media", 200, "Live Album"},
		{album + "?page=3", 200, "Bild 110"},
		{album + "?page=4", 404, ""},
		{album + "?page=bad", 400, ""},
		{"/media/" + image, 200, album + "?page=3#image-" + image},
		{"/media/" + publicRef(t, db, "media", "102"), 404, ""},
		{"/media/albums/" + publicRef(t, db, "albums", "30"), 404, ""},
		{"/media/albums/10", 404, ""},
	} {
		w := contentRequest(c, "GET", tc.path, nil, nil)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) || (tc.code >= 400 && w.Header().Get("Location") != "") {
			t.Errorf("%s: status %d, want %d and %q", tc.path, w.Code, tc.code, tc.want)
		}
	}
}

func TestMediaDownloadHeaders(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(strconv.FormatBool(stream), func(t *testing.T) {
			c, db := liveMediaHandler(t, &mediaBlob{stream: stream})
			image := "/images/" + publicRef(t, db, "media", "101")
			cover := "/media/albums/" + publicRef(t, db, "albums", "10") + "/cover/400"
			for _, path := range []string{image + "/400", cover} {
				for _, tc := range []struct {
					method, header, value, body, length, contentRange string
					status                                            int
				}{
					{"GET", "Range", "", "image bytes", "11", "", 200},
					{"HEAD", "Range", "", "", "11", "", 200},
					{"GET", "Range", "bytes=2-5", "age ", "4", "bytes 2-5/11", 206},
					{"GET", "If-None-Match", `W/"photo-v1"`, "", "", "", 304},
					{"GET", "If-Modified-Since", "Sat, 31 Oct 2026 12:00:00 GMT", "", "", "", 304},
				} {
					w := contentRequest(c, tc.method, path, nil, nil, tc.header, tc.value)
					if w.Code != tc.status || w.Body.String() != tc.body || w.Header().Get("ETag") != `"photo-v1"` || w.Header().Get("Cache-Control") != "private, max-age=300, must-revalidate" {
						t.Fatalf("%s %s %s: %d %v %q", tc.method, path, tc.header, w.Code, w.Header(), w.Body.String())
					}
					if tc.status != 304 && (w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Length") != tc.length || w.Header().Get("Content-Range") != tc.contentRange || w.Header().Get("Accept-Ranges") != "bytes" || w.Header().Get("Last-Modified") == "") {
						t.Errorf("%s %s %s: wrong download headers %v", tc.method, path, tc.header, w.Header())
					}
				}
			}
			if w := contentRequest(c, "GET", image+"/original", nil, nil, "Range", "bytes=2-5"); w.Code != 206 || w.Body.String() != "age " {
				t.Errorf("original range: %d %q", w.Code, w.Body.String())
			}
			if w := contentRequest(c, "GET", image+"/400", nil, nil, "Range", "bytes=100-"); w.Code != 416 {
				t.Errorf("unsatisfiable range: %d", w.Code)
			}
		})
	}
}

func TestMediaDownloadVisibilityAndErrors(t *testing.T) {
	c, db := liveMediaHandler(t, &mediaBlob{})
	image := "/images/" + publicRef(t, db, "media", "101")
	for path, want := range map[string]int{
		image + "/800":     503,
		image + "/invalid": 404,
		"/images/101/400":  404,
		"/images/" + publicRef(t, db, "media", "102") + "/400":                  404,
		"/images/" + publicRef(t, db, "media", "103") + "/original":             404,
		"/images/" + publicRef(t, db, "media", "104") + "/original":             404,
		"/media/albums/" + publicRef(t, db, "albums", "20") + "/cover/400":      404,
		"/media/albums/" + publicRef(t, db, "albums", "30") + "/cover/400":      404,
		"/media/albums/" + publicRef(t, db, "albums", "10") + "/cover/original": 404,
	} {
		if w := contentRequest(c, http.MethodGet, path, nil, nil); w.Code != want {
			t.Errorf("%s: status %d, want %d", path, w.Code, want)
		}
	}
	if _, err := db.Exec("UPDATE media SET deleted_at='2026-10-31T13:00:00Z' WHERE id=101"); err != nil {
		t.Fatal(err)
	}
	if w := contentRequest(c, "GET", image+"/400", nil, nil, "If-None-Match", `"photo-v1"`); w.Code != 404 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("deleted image remained cacheable: %d %v", w.Code, w.Header())
	}
}
