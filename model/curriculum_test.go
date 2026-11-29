package model

import (
	"slices"
	"testing"
)

func TestCurriculumCRUDAndModuleSharing(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()

	progID, err := s.SaveProgram(ctx, 2, "", "Medieninformatik", "Bachelor")
	mustSucceed(t, err)
	_, err = s.SaveProgram(ctx, 2, progID, "Medieninformatik", "Master")
	mustSucceed(t, err)

	regID, err := s.SaveRegulation(ctx, 2, "", progID, "2025", "https://example.invalid/po.pdf", "https://example.invalid/mhb.pdf", true)
	mustSucceed(t, err)
	_, err = s.SaveRegulation(ctx, 2, regID, progID, "2026", "", "", false)
	mustSucceed(t, err)

	modID, err := s.SaveModule(ctx, 2, "", "Verteilte Systeme", "VS", []string{regID})
	mustSucceed(t, err)
	_, err = s.SaveModule(ctx, 2, modID, "Verteilte Systeme II", "VS2", []string{regID})
	mustSucceed(t, err)

	progs, err := s.Programs(ctx)
	mustSucceed(t, err)
	if !slices.ContainsFunc(progs, func(p StudyProgram) bool { return p.ID == progID && p.Degree == "Master" }) {
		t.Fatalf("saved program missing: %+v", progs)
	}
	regs, err := s.Regulations(ctx)
	mustSucceed(t, err)
	if !slices.ContainsFunc(regs, func(r Regulation) bool { return r.ID == regID && r.Year == "2026" && !r.Active }) {
		t.Fatalf("saved regulation missing: %+v", regs)
	}
	mods, err := s.Modules(ctx)
	mustSucceed(t, err)
	if !slices.ContainsFunc(mods, func(m ModuleEntry) bool { return m.ID == modID && slices.Contains(m.RegulationIDs, regID) }) {
		t.Fatalf("saved module missing: %+v", mods)
	}

	mustSucceed(t, s.DeleteModule(ctx, 2, modID))
	mustSucceed(t, s.DeleteRegulation(ctx, 2, regID))
	mustSucceed(t, s.DeleteProgram(ctx, 2, progID))
	_ = db
}
