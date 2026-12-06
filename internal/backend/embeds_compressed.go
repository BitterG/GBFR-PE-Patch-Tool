//go:build compress_embeds

package backend

import (
	"embed"
	"io/fs"

	"gbfrPlayerInfoEdit/internal/embedgz"
)

//go:embed embed_gz/resources/patch_core.dll.gz
var patchCoreDLLGZ []byte

var patchCoreDLL = embedgz.MustGunzip(patchCoreDLLGZ)

//go:embed embed_gz/data/badges.json.gz
var badgeCatalogJSONGZ []byte

var badgeCatalogJSON = embedgz.MustGunzip(badgeCatalogJSONGZ)

//go:embed embed_gz/data/ap_tree_panel_growth.json.gz
var legacyMasteryPanelGrowthJSONGZ []byte

var legacyMasteryPanelGrowthJSON = embedgz.MustGunzip(legacyMasteryPanelGrowthJSONGZ)

//go:embed embed_gz/data/logs_skillboard_layout.json.gz
var logsSkillboardLayoutJSONGZ []byte

var logsSkillboardLayoutJSON = embedgz.MustGunzip(logsSkillboardLayoutJSONGZ)

//go:embed embed_gz/data/logs_skillboard_zh_cn.json.gz
var logsSkillboardChineseJSONGZ []byte

var logsSkillboardChineseJSON = embedgz.MustGunzip(logsSkillboardChineseJSONGZ)

//go:embed embed_gz/data/trait_values.json.gz
var traitValuesJSONGZ []byte

var traitValuesJSON = embedgz.MustGunzip(traitValuesJSONGZ)

//go:embed embed_gz/data/trait_values_202.json.gz
var traitValues202JSONGZ []byte

var traitValues202JSON = embedgz.MustGunzip(traitValues202JSONGZ)

//go:embed embed_gz/data/summon_main_trait_values_202.json.gz
var summonMainTraitValues202JSONGZ []byte

var summonMainTraitValues202JSON = embedgz.MustGunzip(summonMainTraitValues202JSONGZ)

//go:embed embed_gz/data/weapon_stats.json.gz
var loadoutWeaponStatsJSONGZ []byte

var loadoutWeaponStatsJSON = embedgz.MustGunzip(loadoutWeaponStatsJSONGZ)

//go:embed embed_gz/data/skillboard_nodes.json.gz
var skillboardNodesJSONGZ []byte

var skillboardNodesJSON = embedgz.MustGunzip(skillboardNodesJSONGZ)

//go:embed embed_gz/data/skill_names.json.gz
var skillNamesJSONGZ []byte

var skillNamesJSON = embedgz.MustGunzip(skillNamesJSONGZ)

//go:embed embed_gz/data/items.json.gz
var progressionItemsJSONGZ []byte

var progressionItemsJSON = embedgz.MustGunzip(progressionItemsJSONGZ)

//go:embed embed_gz/data/weapons.json.gz
var progressionWeaponsJSONGZ []byte

var progressionWeaponsJSON = embedgz.MustGunzip(progressionWeaponsJSONGZ)

//go:embed embed_gz/data/runtime_patch_catalog.json.gz
var runtimePatchCatalogJSONGZ []byte

var runtimePatchCatalogJSON = embedgz.MustGunzip(runtimePatchCatalogJSONGZ)

//go:embed embed_gz/data/runtime_patch_overrides_2.0.2.json.gz
var runtimePatchRuntimeOverridesJSONGZ []byte

var runtimePatchRuntimeOverridesJSON = embedgz.MustGunzip(runtimePatchRuntimeOverridesJSONGZ)

//go:embed embed_gz/data/quest_names_i18n.csv.gz
var questCSVDataGZ []byte

var questCSVData = embedgz.MustGunzip(questCSVDataGZ)

//go:embed embed_gz/data/sigils.json.gz embed_gz/data/traits.json.gz embed_gz/data/secondary-trait-rules.json.gz
var rawDataFilesGZFS embed.FS

var dataFiles fs.ReadFileFS = embedgz.NewFS(embedgz.MustSub(rawDataFilesGZFS, "embed_gz"))

//go:embed embed_gz/data/summons.json.gz
var summonTypesJSONGZ []byte

var summonTypesJSON = embedgz.MustGunzip(summonTypesJSONGZ)

//go:embed embed_gz/data/summon_skills.json.gz
var summonSkillsJSONGZ []byte

var summonSkillsJSON = embedgz.MustGunzip(summonSkillsJSONGZ)

//go:embed embed_gz/data/summon_sub_params.json.gz
var summonSubParamsJSONGZ []byte

var summonSubParamsJSON = embedgz.MustGunzip(summonSubParamsJSONGZ)

//go:embed embed_gz/data/summon_natural_rules_202.json.gz
var summonNaturalRulesJSONGZ []byte

var summonNaturalRulesJSON = embedgz.MustGunzip(summonNaturalRulesJSONGZ)

//go:embed embed_gz/data/wrightstones.json.gz embed_gz/data/wrightstone_traits.json.gz
var rawWrightstoneDataFilesGZFS embed.FS

var wrightstoneDataFiles fs.ReadFileFS = embedgz.NewFS(embedgz.MustSub(rawWrightstoneDataFilesGZFS, "embed_gz"))
