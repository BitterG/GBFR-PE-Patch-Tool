package main

import (
	"math"
	"strings"
	"testing"
)

func TestSummonGetOptionsIncludesTier3SubParamsAndNewSummonTypes(t *testing.T) {
	opts, err := (&App{}).SummonGetOptions()
	if err != nil {
		t.Fatalf("SummonGetOptions() error = %v", err)
	}

	if got := len(opts.Types); got != 202 {
		t.Fatalf("len(opts.Types) = %d, want 202", got)
	}
	if got := len(opts.SubParams); got != 33 {
		t.Fatalf("len(opts.SubParams) = %d, want 33", got)
	}

	typesByHash := make(map[uint32]SummonOption, len(opts.Types))
	for _, item := range opts.Types {
		if _, dup := typesByHash[item.Hash]; dup {
			t.Fatalf("duplicate summon type hash 0x%08X", item.Hash)
		}
		typesByHash[item.Hash] = item
	}

	wantNewTypes := map[uint32]string{
		0x5586721F: "Lucilius",
		0x28685874: "Rolan",
		0x211833B7: "Goldslime III",
		0x7A9DEB3D: "Ancient Dragon III",
		0x7A3E67C2: "Radis Whitewyrm III",
		0xF052977F: "Evyl Blackwyrm III",
		0xDCE27D2A: "Lilith",
		0x3F572A17: "Pyet-A III",
		0x2CAC4E75: "Referee",
		0xD62E130B: "Cat",
		0xC2DCA1EF: "Wee Pincer III",
		0x6AA2D611: "Wheel of Fate III",
		0xA9DD5819: "Beelzebub",
	}
	for hash, wantEn := range wantNewTypes {
		got, ok := typesByHash[hash]
		if !ok {
			t.Fatalf("missing new summon type 0x%08X", hash)
		}
		if got.NameEn != wantEn {
			t.Errorf("summon type 0x%08X NameEn = %q, want %q", hash, got.NameEn, wantEn)
		}
		if got.Cost != 5 {
			t.Errorf("summon type 0x%08X Cost = %d, want 5", hash, got.Cost)
		}
	}

	subByHash := make(map[uint32]SummonOption, len(opts.SubParams))
	for _, item := range opts.SubParams {
		if _, dup := subByHash[item.Hash]; dup {
			t.Fatalf("duplicate summon sub-param hash 0x%08X", item.Hash)
		}
		if len(item.Values) != item.MaxLevel+1 {
			t.Errorf("sub-param 0x%08X len(Values)=%d, want MaxLevel+1=%d", item.Hash, len(item.Values), item.MaxLevel+1)
		}
		subByHash[item.Hash] = item
	}

	wantTier3 := []struct {
		hash       uint32
		nameEn     string
		isPercent  bool
		maxLevel   int
		noticeCap  float64 // values[2]
		tableMax   float64 // values[9]
	}{
		{0x1C02614A, "Attack Power Up ★★", false, 9, 4000, 7500},
		{0xFE898CD5, "Critical Hit Rate Up ★★", true, 9, 40, 75},
		{0x60684F1B, "Stun Power Up ★★", false, 9, 2.2, 3},
		{0x31AE119A, "Skill Damage Up ★★", true, 9, 40, 75},
		{0x61D46BE4, "Skybound Art Damage Up ★★", true, 9, 40, 75},
		{0x6851EBAE, "Chain Burst Damage Up ★★", true, 9, 120, 200},
		{0x36A671FF, "Normal Attack Damage Cap Up ★★", true, 9, 120, 200},
		{0xD59642C4, "Skill Damage Cap Up ★★", true, 9, 120, 200},
		{0x9EEADC57, "Skybound Art Damage Cap Up ★★", true, 9, 120, 200},
		{0x2C0785CC, "Health Up ★★", false, 9, 6000, 10000},
		{0x61D16DE9, "Healing Cap Up ★★", true, 9, 85, 120},
	}

	for _, tc := range wantTier3 {
		got, ok := subByHash[tc.hash]
		if !ok {
			t.Fatalf("missing Tier-3 sub-param 0x%08X", tc.hash)
		}
		if got.NameEn != tc.nameEn {
			t.Errorf("sub-param 0x%08X NameEn = %q, want %q", tc.hash, got.NameEn, tc.nameEn)
		}
		if got.IsPercent != tc.isPercent {
			t.Errorf("sub-param 0x%08X IsPercent = %v, want %v", tc.hash, got.IsPercent, tc.isPercent)
		}
		if got.MaxLevel != tc.maxLevel {
			t.Errorf("sub-param 0x%08X MaxLevel = %d, want %d", tc.hash, got.MaxLevel, tc.maxLevel)
		}
		if got.Values[2] != tc.noticeCap {
			t.Errorf("sub-param 0x%08X Values[2] = %v, want %v", tc.hash, got.Values[2], tc.noticeCap)
		}
		if got.Values[tc.maxLevel] != tc.tableMax {
			t.Errorf("sub-param 0x%08X Values[%d] = %v, want %v", tc.hash, tc.maxLevel, got.Values[tc.maxLevel], tc.tableMax)
		}
	}
}

func TestValidateSummonUpdateEnforcesSubParamMaxLevel(t *testing.T) {
	app := &App{}
	tier3Hashes := []uint32{
		0x1C02614A, 0xFE898CD5, 0x60684F1B, 0x31AE119A,
		0x61D46BE4, 0x6851EBAE, 0x36A671FF, 0xD59642C4,
		0x9EEADC57, 0x2C0785CC, 0x61D16DE9,
	}

	for _, h := range tier3Hashes {
		max, ok := app.summonSubParamMaxLevel(h)
		if !ok || max != 9 {
			t.Fatalf("summonSubParamMaxLevel(0x%08X) = (%d, %v), want (9, true)", h, max, ok)
		}

		valid := SummonUpdate{
			Index:          0,
			TypeHash:       0x5586721F,
			MainTraitHash:  0x50079A1C,
			SubParamHash:   h,
			MainTraitLevel: 15,
			SubParamLevel:  uint32(max),
			Rank:           3,
		}
		if err := app.validateSummonUpdate(valid); err != nil {
			t.Errorf("validateSummonUpdate(0x%08X, level=%d) unexpected error: %v", h, max, err)
		}

		over := valid
		over.SubParamLevel = uint32(max + 1)
		err := app.validateSummonUpdate(over)
		if err == nil || !strings.Contains(err.Error(), "副参数等级超出上限") {
			t.Errorf("validateSummonUpdate(0x%08X, level=%d) = %v, want sub-param max-level error", h, over.SubParamLevel, err)
		}
	}

	if err := app.validateSummonUpdate(SummonUpdate{Index: 0, TypeHash: 0x5586721F, MainTraitLevel: math.MaxInt32 + 1}); err == nil {
		t.Error("expected error for MainTraitLevel > MaxInt32")
	}
	if err := app.validateSummonUpdate(SummonUpdate{Index: 0, TypeHash: 0x5586721F, Rank: 4}); err == nil {
		t.Error("expected error for Rank > 3")
	}
}
