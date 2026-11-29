package view

type LayoutData struct {
	Page
	Content                                 any
	HasEditor, AdminNavigation, NarrowExams bool
	PendingSubmission                       bool
	PublishedAt, PublishedLabel             string
	Navigation                              SectionNavigation
	BackLink                                *Breadcrumb
}

type SectionNavigation struct {
	Active                                 string
	PostsNested, EventsNested, MediaNested bool
	TeamLinks                              []Breadcrumb
}

type SessionWarning struct {
	CSRF                                         string
	SessionDeadline, SessionAbsolute, SessionNow int64
}

func (p Page) FeedbackPath() string { return p.Feedback.Path }

func (p Page) voteIdentity() VoteIdentity {
	return VoteIdentity{SignedIn: p.SignedIn, CSRF: p.CSRF}
}

func (d LayoutData) SessionWarning() SessionWarning {
	return SessionWarning{CSRF: d.CSRF, SessionDeadline: d.SessionDeadline, SessionAbsolute: d.SessionAbsolute, SessionNow: d.SessionNow}
}

func (p Page) document(content any) LayoutData {
	d := LayoutData{
		Page: p, Content: content,
		HasEditor: p.Editor != nil, AdminNavigation: p.Admin != nil,
		NarrowExams:       p.Upload.Action != "" || p.Submission != nil,
		PendingSubmission: p.Submission != nil && !p.Submission.Reviewing && p.Submission.Entry.Status == "pending",
		Navigation: SectionNavigation{
			Active: p.Active, PostsNested: p.Posts.Thread != nil || p.Editor != nil,
			EventsNested: p.Events.Detail != nil || p.Posts.Thread != nil || p.Editor != nil,
			MediaNested:  p.Media.Detail,
		},
	}
	if p.Active == "account" && p.Preferences.Section != "" {
		d.BackLink = &Breadcrumb{Title: "Zurück zu den Kontoeinstellungen", URL: "/account"}
	}
	if p.Events.Detail != nil {
		d.PublishedAt, d.PublishedLabel = p.Events.Detail.SourcePublishedAt, p.Events.Detail.SourceDateLabel()
	}
	for _, group := range p.Team {
		title := group.Title
		if group.ID == "project" {
			title = "Projektstellen"
		}
		d.Navigation.TeamLinks = append(d.Navigation.TeamLinks, Breadcrumb{Title: title, URL: "/team#team-" + group.ID})
	}
	return d
}

func pageContent(name string, p Page) any {
	if name == "landing" {
		return p.LandingContent()
	}
	return p
}
