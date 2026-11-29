package controller

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/urls"
)

var canonicalQueryKeys = map[string][]string{
	urls.HomePattern: {}, urls.AboutPath: {}, urls.TeamPath: {}, urls.LegalPath: {},
	urls.PrivacyPath: {}, urls.AccessibilityPath: {}, urls.ContactPath: {}, urls.ElectionsPath: {},
	urls.RegulationsPath: {}, urls.CommunityPath: {}, urls.EventPattern: {}, urls.MediaItemPattern: {},
	urls.MeetingsPath:      {"year"},
	urls.PostsPath:         {"page", "search"},
	urls.NewsPath:          {"page", "search"},
	urls.PostPattern:       {"page"},
	urls.EventsPath:        {"page"},
	urls.MediaPath:         {"page"},
	urls.AlbumPattern:      {"page"},
	urls.SitemapPath:       {"page"},
	urls.ExamsPath:         {"page", "search", "program", "degree", "version"},
	urls.ExamModulePattern: {"page", "search", "program", "degree", "version"},
}

func validRouteIDs(r *http.Request) bool {
	for _, name := range []string{"id", "post", "comment", "event", "album", "image", "module", "submission"} {
		if value := r.PathValue(name); value != "" && !publicid.Valid(value) {
			return false
		}
	}
	return true
}

func parsePage(r *http.Request) (int, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return 0, false
	}
	raw, exists := values["page"]
	if !exists {
		return 1, true
	}
	if len(raw) != 1 || raw[0] == "" || strings.Trim(raw[0], "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw[0])
	return n, err == nil && n > 0
}

func (c *Handler) validateRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validRouteIDs(r) {
			c.notFound(w, r)
			return
		}
		if _, ok := parsePage(r); !ok {
			c.pageError(w, "Gib eine gültige Seitenzahl an.", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (c *Handler) validPageRange(w http.ResponseWriter, r *http.Request, total, size int) bool {
	n, ok := parsePage(r)
	if !ok {
		c.pageError(w, "Gib eine gültige Seitenzahl an.", http.StatusBadRequest)
		return false
	}
	if size <= 0 || n > max(1, (total+size-1)/size) {
		c.notFound(w, r)
		return false
	}
	return true
}

func (c *Handler) canonicalize(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			mux.ServeHTTP(w, r)
			return
		}
		candidate := r.Clone(r.Context())
		u := *r.URL
		candidate.URL = &u
		if u.Path != urls.HomePath {
			u.Path = strings.TrimRight(u.Path, "/")
		}
		u.RawPath = ""
		_, pattern := mux.Handler(candidate)
		if pattern == "/" {
			c.notFound(w, r)
			return
		}
		if pattern == "" || strings.HasPrefix(u.Path, urls.AssetsPath) {
			mux.ServeHTTP(w, r)
			return
		}
		parts, path := strings.Split(strings.TrimPrefix(pattern, "GET "), "/"), strings.Split(u.Path, "/")
		for i, part := range parts {
			if strings.HasPrefix(part, "{") && part != "{$}" && part != "{size}" && i < len(path) {
				if value, err := url.PathUnescape(path[i]); err != nil || !publicid.Valid(value) {
					c.notFound(w, r)
					return
				}
			}
		}
		n, ok := parsePage(r)
		if !ok {
			c.pageError(w, "Gib eine gültige Seitenzahl an.", http.StatusBadRequest)
			return
		}
		query := u.Query()
		if _, exists := query["page"]; exists {
			if n == 1 {
				query.Del("page")
			} else {
				query.Set("page", strconv.Itoa(n))
			}
			if encoded := query.Encode(); encoded != r.URL.Query().Encode() {
				u.RawQuery = encoded
			}
		}
		if u.Path != r.URL.Path || u.RawQuery != r.URL.RawQuery {
			target, err := url.Parse(strings.ReplaceAll(u.RequestURI(), "\\", "/"))
			if err != nil || target.Hostname() != "" || target.Scheme != "" || !strings.HasPrefix(target.Path, "/") || strings.HasPrefix(target.Path, "//") {
				c.notFound(w, r)
				return
			}
			http.Redirect(w, r, target.String(), http.StatusPermanentRedirect)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func canonicalURL(r *http.Request) string {
	keys, ok := canonicalQueryKeys[strings.TrimPrefix(r.Pattern, "GET ")]
	if !ok {
		return ""
	}
	q := url.Values{}
	for _, key := range keys {
		for _, value := range r.URL.Query()[key] {
			if value != "" && !(key == "page" && value == "1") {
				q.Add(key, value)
			}
		}
	}
	return (&url.URL{Path: r.URL.Path, RawQuery: q.Encode()}).String()
}
