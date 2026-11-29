package view

type CommonData struct {
	ShowCookieNotice                                                bool
	Organization                                                    Organization
	RegistrationDomains, AccountDomains, ChairEmail, PublicityEmail string
	Title, Active, DocumentTitle, Description, Message              string
	CanonicalURL, BuildLabel, BuildShortRevision, FeedbackPath      string
	SignedIn, CanAdmin, About, Community                            bool
	CSRF                                                            string
	SessionDeadline, SessionAbsolute, SessionNow                    int64
	Breadcrumbs                                                     []Breadcrumb
}

func (p Page) commonData() CommonData {
	return CommonData{
		ShowCookieNotice: p.ShowCookieNotice,
		Organization:     p.Organization, RegistrationDomains: p.RegistrationDomains,
		AccountDomains: p.AccountDomains, ChairEmail: p.ChairEmail, PublicityEmail: p.PublicityEmail,
		Title: p.Title, Active: p.Active, DocumentTitle: p.DocumentTitle, Description: p.Description, Message: p.Message,
		CanonicalURL: p.CanonicalURL, BuildLabel: p.BuildLabel(), BuildShortRevision: p.BuildShortRevision(),
		FeedbackPath: p.Feedback.Path, SignedIn: p.SignedIn, CanAdmin: p.CanAdmin, About: p.About, Community: p.Community,
		CSRF:            p.CSRF,
		SessionDeadline: p.SessionDeadline, SessionAbsolute: p.SessionAbsolute, SessionNow: p.SessionNow,
		Breadcrumbs: p.Breadcrumbs(),
	}
}

func (p CommonData) voteIdentity() VoteIdentity {
	return VoteIdentity{SignedIn: p.SignedIn, CSRF: p.CSRF}
}

func (p Page) voteIdentity() VoteIdentity {
	return VoteIdentity{SignedIn: p.SignedIn, CSRF: p.CSRF}
}

type LayoutData struct {
	CommonData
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

func (d LayoutData) SessionWarning() SessionWarning {
	return SessionWarning{CSRF: d.CSRF, SessionDeadline: d.SessionDeadline, SessionAbsolute: d.SessionAbsolute, SessionNow: d.SessionNow}
}

func (p Page) document(content any) LayoutData {
	d := LayoutData{
		CommonData: p.commonData(), Content: content,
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
	c := p.commonData()
	switch name {
	case "landing":
		return p.LandingContent()
	case "team":
		return struct {
			CommonData
			Team []TeamGroup
		}{c, p.Team}
	case "legal":
		return struct {
			CommonData
			Legal             LegalPage
			LegalUpdatedLabel string
		}{c, p.Legal, p.LegalUpdatedLabel()}
	case "content":
		return struct {
			CommonData
			Meetings MeetingsPage
		}{c, p.Meetings}
	case "exams", "module":
		return struct {
			CommonData
			Exams ExamsPage
		}{c, p.Exams}
	case "upload", "examsettings":
		return struct {
			CommonData
			Upload UploadPage
			Admin  *AdminPage
		}{c, p.Upload, p.Admin}
	case "submission":
		return struct {
			CommonData
			Submission *SubmissionPage
			Admin      *AdminPage
		}{c, p.Submission, p.Admin}
	case "submissions":
		return struct {
			CommonData
			SubmissionList SubmissionListPage
		}{c, p.SubmissionList}
	case "media", "sitemap":
		return struct {
			CommonData
			Media MediaPage
		}{c, p.Media}
	case "posts", "news", "thread", "profile":
		return struct {
			CommonData
			Posts PostsPage
		}{c, p.Posts}
	case "events":
		return struct {
			CommonData
			Events EventsPage
		}{c, p.Events}
	case "editor":
		return struct {
			CommonData
			Editor *ContentEditor
		}{c, p.Editor}
	case "login":
		return struct {
			CommonData
			Login LoginPage
		}{c, p.Login}
	case "preferences":
		return struct {
			CommonData
			Preferences PreferencesPage
		}{c, p.Preferences}
	case "register":
		return struct {
			CommonData
			Register RegisterPage
		}{c, p.Register}
	case "forgot":
		return struct {
			CommonData
			Forgot ForgotPage
		}{c, p.Forgot}
	case "token":
		return struct {
			CommonData
			Token TokenPage
		}{c, p.Token}
	case "invite":
		return struct {
			CommonData
			Invite InvitationPage
		}{c, p.Invite}
	case "feedback":
		return struct {
			CommonData
			Feedback FeedbackPage
		}{c, p.Feedback}
	case "admin":
		return struct {
			CommonData
			Admin *AdminPage
		}{c, p.Admin}
	default:
		return c
	}
}
