package backend

import "fmt"

// overLimitCatalogEntry defines the audited over-limit / overmastery attribute
// metadata shared between save-file stat calculation and GBFR Logs resolution.
type overLimitCatalogEntry struct {
	name      string
	effectID  uint32
	maxValue  float32
	scale     float32
	unit      string
	values    [10]float64
	canonical uint32
}

var overLimitCatalog = func() map[uint32]overLimitCatalogEntry {
	pctCurve := [10]float64{1, 1, 2, 4, 6, 8, 10, 12, 16, 20}
	entries := map[uint32]overLimitCatalogEntry{
		0xC4925BD7: {name: "攻击力", effectID: 0, maxValue: 1000, scale: 1, unit: "flat", values: [10]float64{100, 100, 200, 300, 400, 500, 600, 700, 800, 1000}, canonical: 0xC4925BD7},
		0x52A207B5: {name: "最大HP", effectID: 1, maxValue: 2000, scale: 1, unit: "flat", values: [10]float64{100, 200, 400, 500, 600, 800, 1000, 1200, 1600, 2000}, canonical: 0x52A207B5},
		0x45C65767: {name: "暴击率", effectID: 2, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x45C65767},
		0x6CB38EF3: {name: "昏厥值", effectID: 3, maxValue: 20, scale: 10, unit: "flat", values: [10]float64{0.1, 0.1, 0.2, 0.4, 0.6, 0.8, 1, 1.2, 1.6, 2}, canonical: 0x6CB38EF3},
		0x9A97C049: {name: "能力伤害", effectID: 100, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x9A97C049},
		0x4E42646B: {name: "奥义伤害", effectID: 101, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x4E42646B},
		0x68B39018: {name: "奥义连锁伤害", effectID: 102, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x68B39018},
		0x43B7581D: {name: "普通攻击伤害上限", effectID: 103, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x43B7581D},
		0x9C555433: {name: "能力伤害上限", effectID: 104, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x9C555433},
		0x4A4C093D: {name: "奥义伤害上限", effectID: 105, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x4A4C093D},
		0x54929589: {name: "HP回复上限", effectID: 107, maxValue: 20, scale: 1, unit: "pct", values: pctCurve, canonical: 0x54929589},
	}
	aliases := map[uint32]uint32{
		0xCB63BE55: 0xC4925BD7, 0xDCBD8423: 0xC4925BD7, 0x59DCE1E8: 0xC4925BD7, 0xF203BB15: 0xC4925BD7,
		0x57BBC478: 0x52A207B5, 0x5A51F0CB: 0x52A207B5, 0x9C6375CF: 0x52A207B5, 0xF004E9F2: 0x52A207B5,
		0xC4B86ED7: 0x45C65767, 0xCEB0DBD2: 0x45C65767,
		0xA3545CA1: 0x6CB38EF3, 0x59FBB7D8: 0x6CB38EF3,
	}
	for alias, canonical := range aliases {
		entry := entries[canonical]
		entry.canonical = canonical
		entries[alias] = entry
	}
	return entries
}()

func ResolveLogsTraitName(hash uint32) string {
	catalog, err := LoadCatalog()
	if err == nil {
		if trait := catalog.LookupTraitByHash(hash); trait != nil {
			if name := traitCN[trait.DisplayName]; name != "" {
				return name
			}
		}
	}
	return runtimeNameCN[hash]
}

func ResolveLogsSigilName(hash uint32) string {
	catalog, err := LoadCatalog()
	if err == nil {
		if sigil := catalog.LookupSigilByHash(hash); sigil != nil {
			if name := sigilCN[sigil.DisplayName]; name != "" {
				return name
			}
		}
	}
	return runtimeNameCN[hash]
}

var logsWeaponSkillNameCN = map[uint32]string{
	0x1E1CECCE: "浩劫新星",
}

func ResolveLogsWeaponSkillName(hash uint32) string {
	if name := logsWeaponSkillNameCN[hash]; name != "" {
		return name
	}
	if name := runtimeNameCN[hash]; name != "" {
		return name
	}
	if name, ok := weaponTranscendenceSkills[hash]; ok {
		return name
	}
	return ResolveLogsTraitName(hash)
}

func ResolveLogsWrightstoneNames(wrightstoneHash uint32, traitHashes []uint32) (string, []string) {
	catalog, err := LoadWrightstoneCatalog()
	if err != nil {
		return "", nil
	}
	name := ""
	if stone := catalog.LookupWrightstoneByHash(wrightstoneHash); stone != nil {
		name = wrightstoneCN[stone.DisplayName]
		if name == "" {
			name = stone.DisplayName
		}
	}
	traits := make([]string, len(traitHashes))
	for index, hash := range traitHashes {
		if trait := catalog.LookupTraitByHash(hash); trait != nil {
			traits[index] = wrightstoneTraitCN[trait.DisplayName]
			if traits[index] == "" {
				traits[index] = traitCN[trait.DisplayName]
			}
			if traits[index] == "" {
				traits[index] = trait.DisplayName
			}
		}
		if traits[index] == "" {
			traits[index] = runtimeNameCN[hash]
		}
	}
	return name, traits
}

func ResolveLogsSkillName(hash uint32) string {
	return skillNameForHash(hash)
}

func ResolveLogsSummonNames(typeHash, mainHash, subHash uint32) (typeName, mainName, subName string) {
	catalog, err := loadSummonStatCatalog()
	if err != nil {
		return "", "", ""
	}
	return catalog.types[typeHash].Name, catalog.main[mainHash].Name, catalog.sub[subHash].Name
}

// ResolveLogsOvermastery maps a Logs overmastery effect to the audited
// save-file over-limit catalog for display. Logs does not expose the save slot.
func ResolveLogsOvermastery(id uint32, rawValue float32) (name, attributeHash string, level int, value float64, unit string, ok bool) {
	entry, found := overLimitCatalog[id]
	if !found {
		for _, candidate := range overLimitCatalog {
			if candidate.effectID == id {
				entry, found = candidate, true
				break
			}
		}
	}
	if !found {
		return "", "", 0, 0, "", false
	}
	value = float64(rawValue)
	for index, candidate := range entry.values {
		if candidate == value {
			level = index + 1
			break
		}
	}
	if level == 0 && entry.scale != 0 {
		for index, candidate := range entry.values {
			if candidate*float64(entry.scale) == value {
				level = index + 1
				value = candidate
				break
			}
		}
	}
	return entry.name, fmt.Sprintf("%08X", entry.canonical), level, value, entry.unit, true
}
