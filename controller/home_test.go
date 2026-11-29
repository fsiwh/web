package controller

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/model/events"
	"github.com/fachschaftinformatik/web/model/posts"
)

func TestHomeSelectsFeaturedEventsAndAnnouncements(t *testing.T) {
	c, _ := testApplication(t)
	for i, offset := range []int{2, 5, -2, -5, -10} {
		date := time.Now().AddDate(0, 0, offset).Format("02.01.2006")
		if _, err := c.events.Save(t.Context(), 900, "", events.Draft{Title: fmt.Sprintf("Featured event %d", i), Body: "An event summary", Date: date, Time: "17:00"}, "", nil); err != nil {
			t.Fatal(err)
		}
		kind := "news"
		if i == 4 {
			kind = "discussion"
		}
		if _, err := c.posts.Save(t.Context(), 900, "", posts.Draft{Title: fmt.Sprintf("Homepage item %d", i), Body: "A published item", Type: kind}, ""); err != nil {
			t.Fatal(err)
		}
	}
	page, err := c.home(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var calendar, news []string
	for _, event := range page.Events {
		calendar = append(calendar, event.Title)
	}
	for _, item := range page.Announcements {
		news = append(news, item.Title)
	}
	if want := []string{"Featured event 0", "Featured event 1", "Featured event 2", "Featured event 3"}; !slices.Equal(calendar, want) {
		t.Errorf("featured events = %v, want %v", calendar, want)
	}
	if want := []string{"Homepage item 3", "Homepage item 2", "Homepage item 1"}; !slices.Equal(news, want) {
		t.Errorf("announcements = %v, want %v", news, want)
	}
}
