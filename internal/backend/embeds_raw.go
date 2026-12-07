//go:build !compress_embeds

package backend

import (
	"embed"
	"io/fs"
)

//go:embed data/ap_tree_panel_growth.json
var legacyMasteryPanelGrowthJSON []byte

//go:embed data/logs_skillboard_layout.json
var logsSkillboardLayoutJSON []byte

//go:embed data/logs_skillboard_zh_cn.json
var logsSkillboardChineseJSON []byte

//go:embed data/trait_values.json
var traitValuesJSON []byte

//go:embed data/trait_values_202.json
var traitValues202JSON []byte

//go:embed data/summon_main_trait_values_202.json
var summonMainTraitValues202JSON []byte

//go:embed data/weapon_stats.json
var loadoutWeaponStatsJSON []byte

//go:embed data/skillboard_nodes.json
var skillboardNodesJSON []byte

//go:embed data/skill_names.json
var skillNamesJSON []byte

//go:embed data/items.json
var progressionItemsJSON []byte

//go:embed data/weapons.json
var progressionWeaponsJSON []byte

//go:embed data/sigils.json data/traits.json data/secondary-trait-rules.json
var rawDataFilesFS embed.FS

var dataFiles fs.ReadFileFS = rawDataFilesFS

//go:embed data/summons.json
var summonTypesJSON []byte

//go:embed data/summon_skills.json
var summonSkillsJSON []byte

//go:embed data/summon_sub_params.json
var summonSubParamsJSON []byte

//go:embed data/summon_natural_rules_202.json
var summonNaturalRulesJSON []byte

//go:embed data/wrightstones.json data/wrightstone_traits.json
var rawWrightstoneDataFilesFS embed.FS

var wrightstoneDataFiles fs.ReadFileFS = rawWrightstoneDataFilesFS
