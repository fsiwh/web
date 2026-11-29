package config

import (
	"slices"
	"testing"
)

func TestConfigurationBoundaryValidation(t *testing.T) {
	for _, tc := range []struct {
		name, accounts, registration   string
		wantAccounts, wantRegistration []string
		wantErr                        bool
	}{
		{
			name:             "normalize both lists and discard blank entries",
			accounts:         " Students.Example.invalid, , Staff.Example.invalid ",
			registration:     " , STUDENTS.example.invalid, ",
			wantAccounts:     []string{"students.example.invalid", "staff.example.invalid"},
			wantRegistration: []string{"students.example.invalid"},
		},
		{
			name:         "accounts allowed without self-registration",
			accounts:     "staff.example.invalid",
			wantAccounts: []string{"staff.example.invalid"},
		},
		{
			name:     "empty account policy fails closed",
			accounts: " ,  , ",
			wantErr:  true,
		},
		{
			name:             "registration requires an exact account domain",
			accounts:         "example.invalid",
			registration:     "students.example.invalid",
			wantAccounts:     []string{"example.invalid"},
			wantRegistration: []string{"students.example.invalid"},
			wantErr:          true,
		},
		{
			name:         "URL is not an email domain",
			accounts:     "https://example.invalid",
			wantAccounts: []string{"https://example.invalid"},
			wantErr:      true,
		},
		{
			name:         "email address is not a domain",
			accounts:     "person@example.invalid",
			wantAccounts: []string{"person@example.invalid"},
			wantErr:      true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ACCOUNT_DOMAINS", tc.accounts)
			t.Setenv("REGISTRATION_DOMAINS", tc.registration)
			cfg := New()
			if !slices.Equal(cfg.AccountDomains, tc.wantAccounts) {
				t.Errorf("account domains = %q; want %q", cfg.AccountDomains, tc.wantAccounts)
			}
			if !slices.Equal(cfg.RegistrationDomains, tc.wantRegistration) {
				t.Errorf("registration domains = %q; want %q", cfg.RegistrationDomains, tc.wantRegistration)
			}
			if err := cfg.ValidateDomains(); (err != nil) != tc.wantErr {
				t.Errorf("ValidateDomains() = %v; want error: %t", err, tc.wantErr)
			}
		})
	}
}
