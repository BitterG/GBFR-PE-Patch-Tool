package backend

import (
	"regexp"
	"strconv"
	"strings"
)

// LoadoutPanelBonus is an unconditional value parsed from mastery descriptions.
type LoadoutPanelBonus struct {
	Label        string  `json:"label"`
	Unit         string  `json:"unit"` // flat | pct
	Value        float64 `json:"value"`
	RawValue     float64 `json:"rawValue"`
	RawType      string  `json:"rawType,omitempty"`
	DisplayScale float64 `json:"displayScale"`
	Evidence     string  `json:"evidence,omitempty"`
	Source       string  `json:"source"`
}

var masteryPanelBonusPattern = regexp.MustCompile(`^(最大HP|攻击力|暴击率|昏厥值|防御力|伤害上限|攻击的伤害上限|普通攻击的伤害上限|普通攻击伤害上限|能力的伤害上限|能力伤害上限|奥义的伤害上限|奥义伤害上限|奥义连锁伤害上限|连锁伤害上限)([+-])([0-9]+(?:\.[0-9]+)?)(%)?$`)

// parseMasteryPanelBonus accepts only a complete, unconditional panel line.
func parseMasteryPanelBonus(desc, source string) (LoadoutPanelBonus, bool) {
	match := masteryPanelBonusPattern.FindStringSubmatch(strings.TrimSpace(desc))
	if match == nil {
		return LoadoutPanelBonus{}, false
	}
	value, err := strconv.ParseFloat(match[3], 64)
	if err != nil {
		return LoadoutPanelBonus{}, false
	}
	if match[2] == "-" {
		value = -value
	}
	unit := "flat"
	if match[4] == "%" {
		unit = "pct"
	}
	panel := LoadoutPanelBonus{
		Label: match[1], Unit: unit, Value: value, RawValue: value,
		RawType: "table-number", DisplayScale: 1, Evidence: "2.0.2-table", Source: source,
	}
	if panel.Label == "昏厥值" && panel.Unit == "flat" {
		panel.RawType = "f32"
		panel.DisplayScale = legacyMasteryStunPanelScale
		panel.Value = panel.RawValue * panel.DisplayScale
		panel.Evidence = "2.0.2-table+runtime-display-scale"
	}
	return panel, true
}
