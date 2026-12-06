//go:build !compress_embeds

package main

import (
	"embed"
	"io/fs"
)

//go:embed build/bin/patch_core.dll
var patchCoreDLL []byte

//go:embed all:frontend/dist
var rawAssetsFS embed.FS

var assets fs.FS = rawAssetsFS

//go:embed data/badges.json
var badgeNamesRaw []byte

//go:embed internal/backend/data/quest_names_i18n.csv
var questCSVData []byte

//go:embed data/sigils.json data/traits.json data/secondary-trait-rules.json data/sigil-legality.json
var rawDataFilesFS embed.FS

var dataFiles fs.ReadFileFS = rawDataFilesFS

//go:embed data/summons.json
var summonTypesJSON []byte

//go:embed data/summon_skills.json
var summonSkillsJSON []byte

//go:embed data/summon_sub_params.json
var summonSubParamsJSON []byte

//go:embed data/wrightstones.json data/wrightstone_traits.json
var rawWrightstoneDataFilesFS embed.FS

var wrightstoneDataFiles fs.ReadFileFS = rawWrightstoneDataFilesFS
