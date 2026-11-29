package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
	raw, err := database.New(db).GetSettings(ctx)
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
	for key, value := range map[string]string{
		"Name": d.Name, "FormalName": d.FormalName, "ShortName": d.ShortName, "Institution": d.Institution,
		"Street": d.Street, "PostalCode": d.PostalCode, "City": d.City, "Country": d.Country,
		"HostingName": d.HostingName, "SupervisionName": d.SupervisionName, "PrivacyAuthorityName": d.PrivacyAuthorityName,
	} {
		if strings.TrimSpace(value) == "" {
			fields[key] = "Gib eine Bezeichnung an."
		} else if len([]rune(value)) > 255 {
			fields[key] = "Verwende höchstens 255 Zeichen."
		}
	}
	if !validEmail(d.ContactEmail, false) {
		fields["ContactEmail"] = "Gib eine gültige E-Mail-Adresse ein."
	}
	if _, err := time.Parse(time.DateOnly, d.LegalUpdated); err != nil {
		fields["LegalUpdated"] = "Gib ein gültiges Datum im Format JJJJ-MM-TT ein."
	}
	validURL := func(v string) bool {
		u, err := url.Parse(v)
		return err == nil && u.Host != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http")
	}
	for key, value := range map[string]string{
		"HostingURL": d.HostingURL, "PrivacyURL": d.PrivacyURL,
		"SupervisionURL": d.SupervisionURL, "PrivacyAuthorityURL": d.PrivacyAuthorityURL,
	} {
		if !validURL(value) {
			fields[key] = "Gib eine vollständige HTTP- oder HTTPS-Adresse ein."
		}
	}
	for key, links := range map[string][]Link{
		"SocialLinks": d.SocialLinks, "ElectionLinks": d.ElectionLinks, "RegulationLinks": d.RegulationLinks,
	} {
		if len(links) > 30 {
			fields[key] = "Verwende höchstens 30 Verknüpfungen."
		}
		for _, l := range links {
			if strings.TrimSpace(l.Title) == "" || len([]rune(l.Title)) > 255 || !validURL(l.URL) {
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

func cloneOrg(d OrganizationDetails) OrganizationDetails {
	d.SocialLinks = slices.Clone(d.SocialLinks)
	d.ElectionLinks = slices.Clone(d.ElectionLinks)
	d.RegulationLinks = slices.Clone(d.RegulationLinks)
	return d
}

func (s *OrganizationStore) Current() OrganizationDetails {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneOrg(s.details)
}

func (s *OrganizationStore) Read(ctx context.Context) (OrganizationDetails, error) {
	return LoadOrganization(ctx, s.db)
}

func (s *OrganizationStore) Save(ctx context.Context, user int64, d OrganizationDetails) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return withTxVal(ctx, s.db, func(_ *sql.Tx, q *database.Queries) (map[string]string, error) {
		role, err := editorialRole(ctx, q, user)
		if err != nil {
			return nil, err
		}
		rawBefore, err := q.GetSettings(ctx)
		if err != nil {
			return nil, err
		}
		var before OrganizationDetails
		if err := json.Unmarshal([]byte(rawBefore), &before); err != nil {
			return nil, err
		}
		if role == "editor" {
			p := d
			p.City, p.Street, p.PostalCode, p.Country, p.Office = before.City, before.Street, before.PostalCode, before.Country, before.Office
			p.ContactEmail, p.ChairRole, p.PublicityRole, p.LegalUpdated = before.ContactEmail, before.ChairRole, before.PublicityRole, before.LegalUpdated
			p.SocialLinks, p.ElectionLinks = before.SocialLinks, before.ElectionLinks
			if !reflect.DeepEqual(p, before) {
				return nil, ErrForbidden
			}
		}
		d.LegalUpdated = before.LegalUpdated
		after := d
		before.SocialLinks, after.SocialLinks, before.ElectionLinks, after.ElectionLinks = nil, nil, nil, nil
		if !reflect.DeepEqual(before, after) {
			d.LegalUpdated = time.Now().UTC().Format(time.DateOnly)
		}
		fields := d.Validate()
		for _, check := range []struct{ key, val, group string }{
			{"ChairRole", d.ChairRole, "board"},
			{"PublicityRole", d.PublicityRole, "departments"},
		} {
			if check.val == "" {
				continue
			}
			exists, err := q.HasRole(ctx, database.HasRoleParams{ID: check.val, GroupName: check.group})
			if err != nil {
				return nil, err
			}
			if !exists {
				fields[check.key] = "Wähle eine vorhandene Funktion aus."
			}
		}
		if len(fields) > 0 {
			return fields, nil
		}
		raw, err := json.Marshal(d)
		if err != nil {
			return nil, err
		}
		if err := requireOneRow(q.SaveSettings(ctx, string(raw))); err != nil {
			return nil, err
		}
		s.details = cloneOrg(d)
		return nil, nil
	})
}
