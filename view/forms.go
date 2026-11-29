package view

import "strings"

// fieldInput describes a single text-like control; the template owns its GOV.UK markup.
type fieldInput struct {
	AccountField
	HintEmphasis, InputClass, LabelClass            string
	QuietText, Toggle, DescribeToggle, BarePassword bool
}

func inputField(id, label, kind, autocomplete, value, problem string) fieldInput {
	return fieldInput{AccountField: AccountField{ID: id, Label: label, Type: kind, Autocomplete: autocomplete, Value: value, Error: problem},
		QuietText: kind == "email" || kind == "password" || autocomplete == "username", Toggle: kind == "password"}
}

func (f fieldInput) WithHint(hint string) fieldInput     { f.Hint = hint; return f }
func (f fieldInput) WithEmphasis(text string) fieldInput { f.HintEmphasis = text; return f }
func (f fieldInput) WithClasses(label, input string) fieldInput {
	f.LabelClass, f.InputClass = label, input
	return f
}
func (f fieldInput) WithoutSpellcheck() fieldInput { f.QuietText = true; return f }
func (f fieldInput) WithoutToggle() fieldInput {
	f.Toggle, f.QuietText, f.BarePassword = false, false, true
	return f
}

func (f AccountField) Input(domains string) fieldInput {
	input := fieldInput{AccountField: f, QuietText: true, Toggle: f.Type == "password", DescribeToggle: f.Type == "password"}
	if f.Type == "email" && f.Hint != "" {
		input.HintEmphasis = domains
	}
	return input
}

func fieldDescription(id, hint, problem string) string {
	var ids []string
	if hint != "" {
		ids = append(ids, id+"-hint")
	}
	if problem != "" {
		ids = append(ids, id+"-error")
	}
	return strings.Join(ids, " ")
}

type fieldProblem struct{ ID, Error string }

func (p PreferencesPage) Problems() []fieldProblem {
	var fields []fieldProblem
	for _, field := range p.Fields {
		fields = append(fields, fieldProblem{field.ID, field.Error})
	}
	return formProblems(fields...)
}

func (p AdminPage) Problems() []fieldProblem {
	fields := []fieldProblem{{"admin-form", p.Message}}
	for _, field := range p.Fields {
		fields = append(fields, fieldProblem{field.ErrorAnchor(), field.Error})
	}
	return formProblems(fields...)
}

func (e ContentEditor) Problems() []fieldProblem {
	var fields []fieldProblem
	for _, problem := range e.Errors {
		fields = append(fields, fieldProblem{problem.Field, problem.Message})
	}
	return fields
}

func (u UploadPage) Problems() []fieldProblem {
	var fields []fieldProblem
	for _, id := range u.ErrorFields() {
		anchor := id
		switch id {
		case "date":
			anchor = u.DateAnchor()
		case "program", "degree", "version":
			anchor += "-0"
		}
		fields = append(fields, fieldProblem{anchor, u.Errors[id]})
	}
	return fields
}

func formProblems(fields ...fieldProblem) []fieldProblem {
	var problems []fieldProblem
	for _, field := range fields {
		if field.Error != "" {
			problems = append(problems, field)
		}
	}
	return problems
}

type registrationSelect struct {
	ID, Label, Error string
	Options          []AdminOption
}

func (f registrationSelect) ErrorID() string { return strings.TrimSuffix(f.ID, "_id") }

func (p RegisterPage) ProgramSelect() registrationSelect {
	f := registrationSelect{"program_id", "Studiengang (optional)", p.ProgramError, []AdminOption{{"", "Keine Angabe", p.ProgramID == ""}}}
	for _, program := range p.Programs {
		f.Options = append(f.Options, AdminOption{program.ID, program.Name, p.ProgramID == program.ID})
	}
	return f
}

func (p RegisterPage) DegreeSelect() registrationSelect {
	return registrationSelect{"degree", "Abschluss (optional)", p.DegreeError, []AdminOption{
		{"", "Keine Angabe", p.Degree == ""}, {"bachelor", "Bachelor", p.Degree == "bachelor"}, {"master", "Master", p.Degree == "master"},
	}}
}

func (p RegisterPage) VersionSelect() registrationSelect {
	f := registrationSelect{"version", "Prüfungsordnung (optional)", p.VersionError, []AdminOption{{"", "Keine Angabe", p.Version == ""}}}
	for _, version := range p.Versions {
		f.Options = append(f.Options, AdminOption{version, VersionLabel(version), p.Version == version})
	}
	return f
}

type AdminOption struct {
	Value, Label string
	Selected     bool
}

type AdminField struct {
	ID, Label, Value, Kind, Hint, Error string
	Day, Month, Year                    string
	InvalidDateParts                    map[string]bool
	Options                             []AdminOption
	Links                               []Link
	FixedLinkTitles                     bool
}

func (f AdminField) DatePartInvalid(part string) bool {
	return f.Error != "" && (f.InvalidDateParts == nil || f.InvalidDateParts[part])
}

func (f AdminField) ErrorAnchor() string {
	if f.Kind == "date" {
		for _, part := range []string{"day", "month", "year"} {
			if f.DatePartInvalid(part) {
				return f.ID + "-" + part
			}
		}
		return f.ID + "-day"
	}
	return f.ID
}

func Field(id, label, value, kind string) AdminField {
	return AdminField{ID: id, Label: label, Value: value, Kind: kind}
}

func AttachErrors(fields []AdminField, errors map[string]string) {
	for i := range fields {
		fields[i].Error = errors[fields[i].ID]
	}
}
