package urls

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

func TestApplicationRouteBuilders(t *testing.T) {
	const id = "bG9jYWwtaWQ"
	const post, comment = "summer / term", "notes #1"
	const version = "2026 + 1 & 2"
	for _, tc := range []struct {
		name, pattern, link string
		captures            map[string]string
		query               url.Values
	}{
		{"post", PostPattern, Post(id), map[string]string{"post": id}, nil},
		{"edit post", EditPostPattern, EditPost(id), map[string]string{"post": id}, nil},
		{"edit a comment", EditCommentPattern, EditComment(post, comment), map[string]string{"post": post, "comment": comment}, nil},
		{"vote on a comment", CommentVotePattern, CommentVote(post, comment), map[string]string{"post": post, "comment": comment}, nil},
		{"event", EventPattern, Event(id), map[string]string{"event": id}, nil},
		{"edit event", EditEventPattern, EditEvent(id), map[string]string{"event": id}, nil},
		{"media item", MediaItemPattern, MediaItem(id), map[string]string{"image": id}, nil},
		{"album", AlbumPattern, Album(id), map[string]string{"album": id}, nil},
		{"album cover rendition", AlbumCoverPattern, AlbumCover(id, "400"), map[string]string{"id": id, "size": "400"}, nil},
		{"image rendition", ImagePattern, Image(id, "original"), map[string]string{"id": id, "size": "original"}, nil},
		{"exam module", ExamModulePattern, ExamModule(id), map[string]string{"module": id}, nil},
		{"exam document", ExamDocumentPattern, ExamDocument(id), map[string]string{"id": id}, nil},
		{"author submission", SubmissionPattern, Submission(id), map[string]string{"submission": id}, nil},
		{"author edits submission", EditSubmissionPattern, EditSubmission(id), map[string]string{"submission": id}, nil},
		{"author checks submission", CheckSubmissionPattern, CheckSubmission(id), map[string]string{"submission": id}, nil},
		{"reviewer reviews submission", ReviewSubmissionPattern, ReviewSubmission(id), map[string]string{"submission": id}, nil},
		{"reviewer edits submission", EditAdminSubmissionPattern, EditAdminSubmission(id), map[string]string{"submission": id}, nil},
		{"document", DocumentPattern, Document(id), map[string]string{"id": id}, nil},
		{"user profile", UserPattern, User(id), map[string]string{"id": id}, nil},
		{"admin user detail", AdminUserPattern, AdminUser(id), map[string]string{"id": id}, nil},
		{"admin user password reset", AdminUserPattern + "/reset", EditAdminUser(id), map[string]string{"id": id}, nil},
		{"admin member detail", AdminMemberPattern, AdminMember(id), map[string]string{"id": id}, nil},
		{"admin meeting detail", AdminMeetingPattern, AdminMeeting(id), map[string]string{"id": id}, nil},
		{"admin regulation version", AdminRegulationPattern, AdminRegulation(id, version), map[string]string{"program": id}, url.Values{"version": {version}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link, err := url.Parse(tc.link)
			if err != nil {
				t.Fatalf("invalid link %q: %v", tc.link, err)
			}
			if link.IsAbs() || link.Host != "" || link.Fragment != "" {
				t.Fatalf("link %q must point to an application route without a fragment", tc.link)
			}
			query, err := url.ParseQuery(link.RawQuery)
			if err != nil || !maps.EqualFunc(query, tc.query, slices.Equal[[]string]) {
				t.Errorf("link %q query = %v, %v; want %v", tc.link, query, err, tc.query)
			}
			mux := http.NewServeMux()
			mux.HandleFunc(tc.pattern, func(w http.ResponseWriter, r *http.Request) {
				for key, want := range tc.captures {
					if got := r.PathValue(key); got != want {
						t.Errorf("link %q path value %q = %q; want %q", tc.link, key, got, want)
					}
				}
				w.WriteHeader(http.StatusNoContent)
			})
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.link, nil))
			if w.Code != http.StatusNoContent {
				t.Errorf("link %q did not reach %q: HTTP %d", tc.link, tc.pattern, w.Code)
			}
		})
	}
}
