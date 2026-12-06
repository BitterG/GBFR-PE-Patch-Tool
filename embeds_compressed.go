//go:build compress_embeds

package main

import (
	"embed"
	"io/fs"

	"gbfrPlayerInfoEdit/internal/embedgz"
)

//go:embed embed_gz/build/bin/patch_core.dll.gz
var patchCoreDLLGZ []byte

var patchCoreDLL = embedgz.MustGunzip(patchCoreDLLGZ)

//go:embed all:embed_gz/frontend/dist
var rawAssetsGZFS embed.FS

var assets fs.FS = embedgz.NewFS(embedgz.MustSub(rawAssetsGZFS, "embed_gz"))

//go:embed embed_gz/data/badges.json.gz
var badgeNamesRawGZ []byte

var badgeNamesRaw = embedgz.MustGunzip(badgeNamesRawGZ)

//go:embed embed_gz/internal/backend/data/quest_names_i18n.csv.gz
var questCSVDataGZ []byte

var questCSVData = embedgz.MustGunzip(questCSVDataGZ)

//go:embed embed_gz/data/sigils.json.gz embed_gz/data/traits.json.gz embed_gz/data/secondary-trait-rules.json.gz embed_gz/data/sigil-legality.json.gz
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

//go:embed embed_gz/data/wrightstones.json.gz embed_gz/data/wrightstone_traits.json.gz
var rawWrightstoneDataFilesGZFS embed.FS

var wrightstoneDataFiles fs.ReadFileFS = embedgz.NewFS(embedgz.MustSub(rawWrightstoneDataFilesGZFS, "embed_gz"))
