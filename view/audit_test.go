package view

import (
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/audit"
)

func TestAuditLabelsExhaustiveAndHumanReadable(t *testing.T) {
	for _, meta := range audit.AllEvents() {
		label := AuditEventLabel(meta.Event)
		if label == "" || label == "Aktivität" || label == string(meta.Event) || strings.Contains(label, ".") || strings.Contains(label, "_") {
			t.Errorf("event %q has missing or tag-like label %q", meta.Event, label)
		}
	}
	for _, category := range audit.AllCategories() {
		label := AuditCategoryLabel(category)
		if label == "" || label == "Sonstiges" || label == string(category) {
			t.Errorf("category %q has missing or tag-like label %q", category, label)
		}
	}
	for _, outcome := range audit.AllOutcomes() {
		label := AuditOutcomeLabel(outcome)
		if label == "" || label == "Unbekannt" || label == string(outcome) {
			t.Errorf("outcome %q has missing or tag-like label %q", outcome, label)
		}
		if colour := (AuditEntry{Outcome: outcome}).OutcomeColour(); colour == "grey" {
			t.Errorf("outcome %q has fallback grey colour", outcome)
		}
	}
	if got := AuditEventLabel("unknown.raw_tag"); strings.Contains(got, "unknown") {
		t.Errorf("unknown event leaked raw tag: %q", got)
	}
	if got := AuditOutcomeLabel("unknown_outcome"); strings.Contains(got, "unknown") {
		t.Errorf("unknown outcome leaked raw tag: %q", got)
	}
	if got := (AuditEntry{Reason: "unmapped_raw_reason"}).DetailLabel(); got != "" {
		t.Errorf("unmapped reason leaked raw tag: %q", got)
	}
}
