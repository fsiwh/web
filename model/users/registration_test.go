package users

import (
	"strings"
	"testing"
)

func TestRegistrationValidatesNameEmailAndPassword(t *testing.T) {
	s := NewService(nil, "https://example.invalid", DomainPolicy{
		Registration: []string{"students.example.invalid"},
		Accounts:     []string{"students.example.invalid", "council.example.invalid"},
	})
	const email = "person@students.example.invalid"
	const password = "test password"
	for _, tc := range []struct {
		name, person, email, password string
		invalid                       [3]bool
	}{
		{"required fields", "", "", "", [3]bool{true, true, true}},
		{"name too short", " A ", email, password, [3]bool{true, false, false}},
		{"name too long", strings.Repeat("é", 65), email, password, [3]bool{true, false, false}},
		{"account domain is not a registration domain", "Test Person", "person@council.example.invalid", password, [3]bool{false, true, false}},
		{"seven Unicode characters", "Test Person", email, "äöüßéèñ", [3]bool{false, false, true}},
		{"eight Unicode characters", "Test Person", email, "äöüßéèñø", [3]bool{}},
		{"password whitespace counts", "Test Person", email, " a b c d", [3]bool{}},
		{"long password with mixed-case domain", "  Test Person  ", "Person@STUDENTS.EXAMPLE.INVALID", strings.Repeat("x", 73), [3]bool{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, email, password := s.RegistrationErrors(tc.person, tc.email, tc.password)
			got := [3]bool{name != "", email != "", password != ""}
			if got != tc.invalid {
				t.Errorf("invalid name/email/password = %v, want %v", got, tc.invalid)
			}
		})
	}
}
