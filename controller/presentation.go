package controller

import (
	"github.com/fachschaftinformatik/web/model"
	"github.com/fachschaftinformatik/web/view"
)

func postView(p model.Post) view.Post             { return view.Post(p) }
func commentView(c model.Comment) view.Comment    { return view.Comment(c) }
func eventView(e model.Event) view.Event          { return view.Event(e) }
func imageView(i model.Image) view.Image          { return view.Image(i) }
func documentView(d model.Document) view.Document { return view.Document(d) }
func memberView(m model.Member) view.Member       { return view.Member(m) }
func userView(u model.User) view.User             { return view.User(u) }

func threadView(t model.Thread) view.Thread {
	return view.Thread{Post: view.Post(t.Post), Updated: t.Updated, EventDate: t.EventDate,
		Location: t.Location, Replies: mapRecords(t.Replies, commentView)}
}
func assignmentView(a model.Assignment) view.Assignment {
	return view.Assignment{ModuleID: a.ModuleID, ProgramID: a.ProgramID, Version: a.Version,
		Title: a.Title, Program: a.Program, Degree: model.DegreeLabel(a.Degree), Value: a.Key()}
}
func examView(e model.Exam) view.Exam {
	return view.Exam{ID: e.ID, Title: e.Title, Program: e.Program, Version: e.Version,
		ExamDate: e.Date, Description: e.Description, Degree: e.Degree, ModuleID: e.ModuleID,
		ProgramID: e.ProgramID, Pages: e.Pages, Number: e.Number, Bytes: e.Bytes,
		Assignments: mapRecords(e.Assignments, assignmentView)}
}
func moduleView(m model.Module) view.Module {
	return view.Module{ID: m.ID, Title: m.Title, ProgramID: m.ProgramID, Program: m.Program,
		StudyProgram: m.StudyProgram, Degree: m.Degree, Exams: mapRecords(m.Exams, examView)}
}
func submissionView(s model.Submission) view.Submission {
	return view.Submission{ID: s.ID, Name: s.Name, Title: s.Title, Program: s.Program,
		ModuleID: s.ModuleID, Version: s.Version, Date: s.Date, Comment: s.Comment,
		RevisionOf: s.RevisionOf, UserPublicID: s.UserPublicID, UserID: s.UserID,
		Status: view.SubmissionStatus(s.Status), CreatedAt: s.CreatedAt,
		SubmittedAt: s.SubmittedAt, ReviewedAt: s.ReviewedAt,
		Documents: mapRecords(s.Documents, examView), Count: s.Count, ModuleCount: s.ModuleCount,
		Assignments: mapRecords(s.Assignments, assignmentView), SharedAssignments: s.SharedAssignments,
		EditToken: s.EditToken}
}
func albumView(a model.Album) view.Album {
	return view.Album{ID: a.ID, Title: a.Title, OriginalCount: a.OriginalCount,
		Cover: view.Image(a.Cover), PageSize: model.MediaPageSize}
}
func meetingView(m model.Meeting) view.Meeting {
	return view.Meeting{Year: m.Year, Number: m.Number, Date: m.Date, Documents: mapRecords(m.Documents, documentView)}
}
func publicationView(p model.Publication) view.Publication {
	return view.Publication{ID: p.ID, Owner: p.Owner, Date: p.Date, Kind: p.Kind,
		Filename: p.Filename, PublicID: p.PublicID, Number: p.Number, Bytes: len(p.Data), Published: p.Published}
}
func mapRecords[T, U any](values []T, convert func(T) U) []U {
	if values == nil {
		return nil
	}
	result := make([]U, len(values))
	for i, v := range values {
		result[i] = convert(v)
	}
	return result
}
