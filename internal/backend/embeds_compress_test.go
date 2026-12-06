package backend

import (
	"bytes"
	"io/fs"
	"os"
	"testing"
)

func TestBackendEmbeddedPayloadsMatchDiskByteForByte(t *testing.T) {
	byteChecks := []struct {
		name string
		got  []byte
		path string
	}{
		{"patchCoreDLL", patchCoreDLL, "resources/patch_core.dll"},
		{"badgeCatalogJSON", badgeCatalogJSON, "data/badges.json"},
		{"legacyMasteryPanelGrowthJSON", legacyMasteryPanelGrowthJSON, "data/ap_tree_panel_growth.json"},
		{"logsSkillboardLayoutJSON", logsSkillboardLayoutJSON, "data/logs_skillboard_layout.json"},
		{"logsSkillboardChineseJSON", logsSkillboardChineseJSON, "data/logs_skillboard_zh_cn.json"},
		{"traitValuesJSON", traitValuesJSON, "data/trait_values.json"},
		{"traitValues202JSON", traitValues202JSON, "data/trait_values_202.json"},
		{"summonMainTraitValues202JSON", summonMainTraitValues202JSON, "data/summon_main_trait_values_202.json"},
		{"loadoutWeaponStatsJSON", loadoutWeaponStatsJSON, "data/weapon_stats.json"},
		{"skillboardNodesJSON", skillboardNodesJSON, "data/skillboard_nodes.json"},
		{"skillNamesJSON", skillNamesJSON, "data/skill_names.json"},
		{"progressionItemsJSON", progressionItemsJSON, "data/items.json"},
		{"progressionWeaponsJSON", progressionWeaponsJSON, "data/weapons.json"},
		{"runtimePatchCatalogJSON", runtimePatchCatalogJSON, "data/runtime_patch_catalog.json"},
		{"runtimePatchRuntimeOverridesJSON", runtimePatchRuntimeOverridesJSON, "data/runtime_patch_overrides_2.0.2.json"},
		{"questCSVData", questCSVData, "data/quest_names_i18n.csv"},
		{"summonTypesJSON", summonTypesJSON, "data/summons.json"},
		{"summonSkillsJSON", summonSkillsJSON, "data/summon_skills.json"},
		{"summonSubParamsJSON", summonSubParamsJSON, "data/summon_sub_params.json"},
		{"summonNaturalRulesJSON", summonNaturalRulesJSON, "data/summon_natural_rules_202.json"},
	}
	for _, tc := range byteChecks {
		want, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("read disk %s: %v", tc.path, err)
		}
		if !bytes.Equal(tc.got, want) {
			t.Fatalf("%s mismatch vs %s (got %d bytes, want %d bytes)", tc.name, tc.path, len(tc.got), len(want))
		}
	}

	fsChecks := []struct {
		fsys  fs.ReadFileFS
		paths []string
	}{
		{
			fsys: dataFiles,
			paths: []string{
				"data/sigils.json",
				"data/traits.json",
				"data/secondary-trait-rules.json",
			},
		},
		{
			fsys: wrightstoneDataFiles,
			paths: []string{
				"data/wrightstones.json",
				"data/wrightstone_traits.json",
			},
		},
	}
	for _, group := range fsChecks {
		for _, p := range group.paths {
			want, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read disk %s: %v", p, err)
			}
			got, err := group.fsys.ReadFile(p)
			if err != nil {
				t.Fatalf("embed ReadFile(%s): %v", p, err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("embed %s mismatch (got %d bytes, want %d bytes)", p, len(got), len(want))
			}
		}
	}
}
