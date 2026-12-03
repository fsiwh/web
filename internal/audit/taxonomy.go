package audit

import "slices"

type Outcome string

const (
	OutcomeSuccess Outcome = "success"
	OutcomeDenied  Outcome = "denied"
	OutcomeFailure Outcome = "failure"
	OutcomePending Outcome = "pending"
)

type Category string

const (
	CategoryAccount Category = "account"
	CategoryAccess  Category = "access"
	CategoryContent Category = "content"
	CategoryExams   Category = "exams"
)

type Event string

const (
	// Account
	EventAccountLogin              Event = "account.login"
	EventAccountLogout             Event = "account.logout"
	EventAccountRegister           Event = "account.register"
	EventAccountVerification       Event = "account.verification"
	EventAccountPasswordReset      Event = "account.password_reset"
	EventAccountInvitationAccepted Event = "account.invitation_accepted"
	EventAccountUpdated            Event = "account.updated"

	// Access & Sessions
	EventAccessDenied   Event = "access.denied"
	EventSessionRevoked Event = "session.revoked"

	// Content (Editorial)
	EventContentNewsSaved        Event = "content.news_saved"
	EventContentDiscussionSaved  Event = "content.discussion_saved"
	EventContentCommentEdited    Event = "content.comment_edited"
	EventContentEventSaved       Event = "content.event_saved"
	EventContentMeetingPublished Event = "content.meeting_published"
	EventContentPhotoVisibility  Event = "content.photo_visibility"
	EventContentMemberSaved      Event = "content.member_saved"
	EventContentFunctionSaved    Event = "content.function_saved"
	EventContentSettingsSaved    Event = "content.settings_saved"

	// Exams & Curriculum
	EventExamSubmitted         Event = "exam.submitted"
	EventExamReviewed          Event = "exam.reviewed"
	EventExamSubmissionEdited  Event = "exam.submission_edited"
	EventExamDraftSaved        Event = "exam.draft_saved"
	EventExamDocumentAccessed  Event = "exam.document_accessed"
	EventExamSettingsSaved     Event = "exam.settings_saved"
	EventExamCurriculumSaved   Event = "exam.curriculum_saved"
	EventExamCurriculumDeleted Event = "exam.curriculum_deleted"
)

type EventMeta struct {
	Event     Event
	Category  Category
	Editorial bool
}

var outcomeOrder = []Outcome{
	OutcomeSuccess,
	OutcomePending,
	OutcomeDenied,
	OutcomeFailure,
}

var categoryOrder = []Category{
	CategoryAccount,
	CategoryAccess,
	CategoryContent,
	CategoryExams,
}

var eventRegistry = []EventMeta{
	{EventAccountLogin, CategoryAccount, false},
	{EventAccountLogout, CategoryAccount, false},
	{EventAccountRegister, CategoryAccount, false},
	{EventAccountVerification, CategoryAccount, false},
	{EventAccountPasswordReset, CategoryAccount, false},
	{EventAccountInvitationAccepted, CategoryAccount, false},
	{EventAccountUpdated, CategoryAccount, false},

	{EventAccessDenied, CategoryAccess, false},
	{EventSessionRevoked, CategoryAccess, false},

	{EventContentNewsSaved, CategoryContent, true},
	{EventContentDiscussionSaved, CategoryContent, true},
	{EventContentCommentEdited, CategoryContent, true},
	{EventContentEventSaved, CategoryContent, true},
	{EventContentMeetingPublished, CategoryContent, true},
	{EventContentPhotoVisibility, CategoryContent, true},
	{EventContentMemberSaved, CategoryContent, true},
	{EventContentFunctionSaved, CategoryContent, true},
	{EventContentSettingsSaved, CategoryContent, true},

	{EventExamSubmitted, CategoryExams, true},
	{EventExamReviewed, CategoryExams, true},
	{EventExamSubmissionEdited, CategoryExams, true},
	{EventExamDraftSaved, CategoryExams, false},
	{EventExamDocumentAccessed, CategoryExams, false},
	{EventExamSettingsSaved, CategoryExams, false},
	{EventExamCurriculumSaved, CategoryExams, false},
	{EventExamCurriculumDeleted, CategoryExams, false},
}

var eventByKey = func() map[Event]EventMeta {
	m := make(map[Event]EventMeta, len(eventRegistry))
	for _, meta := range eventRegistry {
		m[meta.Event] = meta
	}
	return m
}()

func AllOutcomes() []Outcome {
	return slices.Clone(outcomeOrder)
}

func AllCategories() []Category {
	return slices.Clone(categoryOrder)
}

func EditorialCategories() []Category {
	return []Category{CategoryContent, CategoryExams}
}

func AllEvents() []EventMeta {
	return slices.Clone(eventRegistry)
}

func ValidOutcome(o Outcome) bool {
	return slices.Contains(outcomeOrder, o)
}

func ValidCategory(c Category) bool {
	return slices.Contains(categoryOrder, c)
}

func EventCategory(e Event) Category {
	if meta, ok := eventByKey[e]; ok {
		return meta.Category
	}
	return CategoryAccount
}
