package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
)

type Link struct{ Title, URL string }

type OrganizationDetails struct {
	Name, FormalName, ShortName, Institution    string
	City, Street, PostalCode, Country, Office   string
	ContactEmail                                string
	ChairRole                                   string `json:"ChairResponsibility"`
	PublicityRole                               string `json:"PublicityResponsibility"`
	LegalUpdated                                string
	HostingName, HostingURL, PrivacyURL         string
	SupervisionName, SupervisionURL             string
	PrivacyAuthorityName, PrivacyAuthorityURL   string
	SocialLinks, ElectionLinks, RegulationLinks []Link
}

func LoadOrganization(ctx context.Context, db *sql.DB) (OrganizationDetails, error) {
	var d OrganizationDetails
	raw, err := database.New(db).LoadOrganizationSettings(ctx)
	if err != nil {
		return d, fmt.Errorf("load organization settings: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return d, err
	}
	if fields := d.Validate(); len(fields) > 0 {
		return d, fmt.Errorf("invalid organization settings: %v", fields)
	}
	return d, nil
}

func (d OrganizationDetails) Validate() map[string]string {
	fields := map[string]string{}
	for key, value := range map[string]string{"Name": d.Name, "FormalName": d.FormalName, "ShortName": d.ShortName, "Institution": d.Institution, "Street": d.Street, "PostalCode": d.PostalCode, "City": d.City, "Country": d.Country, "HostingName": d.HostingName, "SupervisionName": d.SupervisionName, "PrivacyAuthorityName": d.PrivacyAuthorityName} {
		if strings.TrimSpace(value) == "" {
			fields[key] = "Gib eine Bezeichnung an."
		} else if len([]rune(value)) > 255 {
			fields[key] = "Verwende höchstens 255 Zeichen."
		}
	}
	if a, err := mail.ParseAddress(d.ContactEmail); err != nil || a.Address != d.ContactEmail {
		fields["ContactEmail"] = "Gib eine gültige E-Mail-Adresse ein."
	}
	if _, err := time.Parse(time.DateOnly, d.LegalUpdated); err != nil {
		fields["LegalUpdated"] = "Gib ein gültiges Datum im Format JJJJ-MM-TT ein."
	}
	validURL := func(value string) bool {
		u, err := url.Parse(value)
		return err == nil && u.Host != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http")
	}
	for key, value := range map[string]string{"HostingURL": d.HostingURL, "PrivacyURL": d.PrivacyURL, "SupervisionURL": d.SupervisionURL, "PrivacyAuthorityURL": d.PrivacyAuthorityURL} {
		if !validURL(value) {
			fields[key] = "Gib eine vollständige HTTP- oder HTTPS-Adresse ein."
		}
	}
	for key, links := range map[string][]Link{"SocialLinks": d.SocialLinks, "ElectionLinks": d.ElectionLinks, "RegulationLinks": d.RegulationLinks} {
		if len(links) > 30 {
			fields[key] = "Verwende höchstens 30 Verknüpfungen."
		}
		for _, link := range links {
			if strings.TrimSpace(link.Title) == "" || len([]rune(link.Title)) > 255 || !validURL(link.URL) {
				fields[key] = "Gib für jede Verknüpfung eine Bezeichnung und eine vollständige HTTP- oder HTTPS-Adresse ein."
			}
		}
	}
	return fields
}

type OrganizationStore struct {
	db      *sql.DB
	mu      sync.RWMutex
	details OrganizationDetails
}

func NewOrganization(ctx context.Context, db *sql.DB) (*OrganizationStore, error) {
	d, err := LoadOrganization(ctx, db)
	if err != nil {
		return nil, err
	}
	return &OrganizationStore{db: db, details: d}, nil
}

func clone(d OrganizationDetails) OrganizationDetails {
	d.SocialLinks = slices.Clone(d.SocialLinks)
	d.ElectionLinks = slices.Clone(d.ElectionLinks)
	d.RegulationLinks = slices.Clone(d.RegulationLinks)
	return d
}

func (s *OrganizationStore) Current() OrganizationDetails {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clone(s.details)
}

func (s *OrganizationStore) Read(ctx context.Context) (OrganizationDetails, error) {
	return LoadOrganization(ctx, s.db)
}

func (s *OrganizationStore) Save(ctx context.Context, user int64, d OrganizationDetails) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := database.New(tx)
	role, err := q.GetEditorialRole(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrForbidden
	} else if err != nil {
		return nil, err
	}
	rawBefore, err := q.LoadOrganizationSettings(ctx)
	if err != nil {
		return nil, err
	}
	var before OrganizationDetails
	if err := json.Unmarshal([]byte(rawBefore), &before); err != nil {
		return nil, err
	}
	if role == "editor" {
		protected := d
		protected.City, protected.Street, protected.PostalCode, protected.Country, protected.Office = before.City, before.Street, before.PostalCode, before.Country, before.Office
		protected.ContactEmail, protected.ChairRole, protected.PublicityRole = before.ContactEmail, before.ChairRole, before.PublicityRole
		protected.SocialLinks, protected.ElectionLinks = before.SocialLinks, before.ElectionLinks
		protected.LegalUpdated = before.LegalUpdated
		if !reflect.DeepEqual(protected, before) {
			return nil, ErrForbidden
		}
	}
	d.LegalUpdated = before.LegalUpdated
	after := d
	before.SocialLinks, after.SocialLinks = nil, nil
	before.ElectionLinks, after.ElectionLinks = nil, nil
	if !reflect.DeepEqual(before, after) {
		d.LegalUpdated = time.Now().UTC().Format(time.DateOnly)
	}
	fields := d.Validate()
	for key, value := range map[string]string{"ChairRole": d.ChairRole, "PublicityRole": d.PublicityRole} {
		group := "board"
		if key == "PublicityRole" {
			group = "departments"
		}
		if value == "" {
			continue
		}
		exists, err := q.HasOrganizationFunction(ctx, database.HasOrganizationFunctionParams{ID: value, GroupName: group})
		if err != nil {
			return nil, err
		}
		if !exists {
			fields[key] = "Wähle eine vorhandene Funktion aus."
		}
	}
	if len(fields) > 0 {
		return fields, nil
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	count, err := q.SaveOrganizationSettings(ctx, string(raw))
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, sql.ErrNoRows
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.details = clone(d)
	return nil, nil
}
