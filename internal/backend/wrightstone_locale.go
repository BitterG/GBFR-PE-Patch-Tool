package backend

var wrightstoneCN = map[string]string{
	"Dread Wrightstone":         "畏惧之祝福",
	"Vitality Wrightstone":      "生机之祝福",
	"Fortification Wrightstone": "镇守之祝福",
	"Sequestration Wrightstone": "隔绝之祝福",
}

// wrightstoneRuntimeEN maps non-0131 wrightstone item hashes (verified against Nenkai item_ids and XXHash32Custom) to English names.
var wrightstoneRuntimeEN = map[uint32]string{
	0x21DAD920: "Vitality Wrightstone",      // ITEM_26_9999
	0x2CDFA192: "Vitality Wrightstone",      // ITEM_26_0012
	0x3EF6DEF5: "Vitality Wrightstone",      // ITEM_26_0130
	0x4E3989B8: "Dread Wrightstone",         // ITEM_25_0012
	0x68B1AE43: "Vitality Wrightstone",      // ITEM_26_0020
	0x7A1CF760: "Sequestration Wrightstone", // ITEM_28_0020
	0xA90975B8: "Dread Wrightstone",         // ITEM_25_1000
	0xAAE10C28: "Dread Wrightstone",         // ITEM_25_0010
	0xBCDBC4B6: "Dread Wrightstone",         // ITEM_25_0130
	0xD2C1330F: "Sequestration Wrightstone", // ITEM_28_1000
}

// LookupWrightstoneHashEN returns the canonical English wrightstone name for known runtime item hashes.
func LookupWrightstoneHashEN(hash uint32) string {
	return wrightstoneRuntimeEN[hash]
}

var wrightstoneTraitCN = map[string]string{
	"Provoke":                 "挑衅",
	"Blight Resistance":       "灾祸抗性",
	"Fast Learner":            "获得经验值",
	"Rupie Tycoon":            "获得金币",
	"Path to Mastery":         "获得MSP",
	"Paralysis Resistance":    "麻痹抗性",
	"SBA Sealed Resistance":   "奥义封印抗性",
	"Skill Sealed Resistance": "能力封印抗性",
	"Glaciate Resistance":     "冰冻抗性",
	"Sandtomb Resistance":     "泥沙抗性",
	"Improved Healing":        "回复性能",
	"Defense Down Resistance": "防御DOWN抗性",
	"Dizzy Resistance":        "昏迷抗性",
	"Poison Resistance":       "中毒抗性",
	"Darkflame Resistance":    "异能耐受",
	"Held Under Resistance":   "水牢抗性",
	"Burn Resistance":         "灼热抗性",
	"Slow Resistance":         "缓速抗性",
}

func cnWrightstone(en string) string {
	if !useChinese() {
		return en
	}
	if v, ok := wrightstoneCN[en]; ok {
		return v
	}
	return en
}

// Blessing legality comes from data/wrightstone_traits.json; display names use
// the same authoritative bilingual trait catalog as sigils and weapon skills.
func cnWrightstoneTrait(en string) string {
	if !useChinese() {
		return en
	}
	if v, ok := wrightstoneTraitCN[en]; ok {
		return v
	}
	return cnTrait(en)
}
