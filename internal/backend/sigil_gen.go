package backend

import (
	"fmt"
	"math"
	"strings"
)

type QueueItem struct {
	SigilID            string `json:"sigilId"`
	SigilName          string `json:"sigilName"`
	Level              int    `json:"level"`
	PrimaryTraitID     string `json:"primaryTraitId"`
	PrimaryTraitName   string `json:"primaryTraitName"`
	PrimaryLevel       int    `json:"primaryLevel"`
	SecondaryTraitID   string `json:"secondaryTraitId"`
	SecondaryTraitName string `json:"secondaryTraitName"`
	SecondaryLevel     int    `json:"secondaryLevel"`
	Quantity           int    `json:"quantity"`
	LegalityStatus     string `json:"legalityStatus"`
	LegalityMessage    string `json:"legalityMessage"`
}

// SigilGen provides catalog-backed sigil normalization for offline loadout drafts.
type SigilGen struct {
	catalog *Catalog
}

const (
	sigilWritableLevelMax = 50
	generatorQuantityMax  = 999
)

func highestLevel(levels []int, fallback int) int {
	maxLevel := fallback
	for _, level := range levels {
		if level > maxLevel {
			maxLevel = level
		}
	}
	return maxLevel
}

func effectCurveMax(levels []int, fallback int) int {
	maxLevel := 0
	for _, level := range levels {
		if level > maxLevel {
			maxLevel = level
		}
	}
	if maxLevel > 0 {
		return maxLevel
	}
	return fallback
}

func (sg *SigilGen) loadCatalogLocked() error {
	c, err := LoadCatalog()
	if err != nil {
		return err
	}
	sg.catalog = c
	return nil
}

func (sg *SigilGen) normalizeQueueItem(item QueueItem) (QueueItem, LegalityReport, error) {
	if sg.catalog == nil {
		if err := sg.loadCatalogLocked(); err != nil {
			return item, LegalityReport{}, err
		}
	}
	if item.Quantity <= 0 {
		report := newLegalityReport(LegalityImpossible, false, "数量至少为 1")
		return item, report, nil
	}
	if item.Quantity > generatorQuantityMax {
		report := newLegalityReport(LegalityImpossible, false, fmt.Sprintf("数量不能超过 %d", generatorQuantityMax))
		return item, report, nil
	}
	sigil, err := sg.catalog.RequireSigil(item.SigilID)
	if err != nil {
		report := newLegalityReport(LegalityImpossible, false, err.Error())
		return item, report, nil
	}
	item.SigilName = displaySigilName(sigil)
	reasons := make([]string, 0, 8)
	if strings.EqualFold(item.SigilID, "GEEN_142_02") {
		reasons = append(reasons, "Seven Net 使用特殊记录标记，将按已验证的 flags=22 写入")
	}

	if err := validateStoredLevel(item.Level, "因子等级"); err != nil {
		return item, newLegalityReport(LegalityImpossible, false, err.Error()), nil
	}
	sigilLevels, err := sg.catalog.RequireSigilLevels(sigil)
	if err != nil {
		return item, LegalityReport{}, err
	}
	if item.Level < 1 || item.Level > highestLevel(sigilLevels, 1) {
		reasons = append(reasons, fmt.Sprintf("因子等级 %d 偏离目录自然范围 1 到 %d", item.Level, highestLevel(sigilLevels, 1)))
	}
	if item.Level > sigilWritableLevelMax {
		return item, newLegalityReport(LegalityImpossible, false, fmt.Sprintf("因子等级 %d 超过修改上限 %d", item.Level, sigilWritableLevelMax)), nil
	}

	primaryID := item.PrimaryTraitID
	if primaryID == "" {
		primaryID = sigil.PrimaryTraitID
	}
	primaryTrait, err := sg.catalog.RequireTrait(primaryID)
	if err != nil {
		return item, LegalityReport{}, err
	}
	item.PrimaryTraitID = primaryTrait.InternalID
	item.PrimaryTraitName = cnTrait(primaryTrait.DisplayName)
	if _, err := requireTraitLevels(primaryTrait, "主特性"); err != nil {
		return item, LegalityReport{}, err
	}
	if err := validateStoredLevel(item.PrimaryLevel, "主特性等级"); err != nil {
		return item, newLegalityReport(LegalityImpossible, false, err.Error()), nil
	}
	primaryLevels, err := requireTraitLevels(primaryTrait, "主特性")
	if err != nil {
		return item, LegalityReport{}, err
	}
	primaryWritableMax := effectCurveMax(primaryLevels, 15)
	if item.PrimaryLevel > primaryWritableMax {
		return item, newLegalityReport(LegalityImpossible, false, fmt.Sprintf("主特性 %s 的等级 %d 超过技能效果曲线上限 %d", item.PrimaryTraitName, item.PrimaryLevel, primaryWritableMax)), nil
	}
	if primaryTrait.InternalID != sigil.PrimaryTraitID {
		reasons = append(reasons, fmt.Sprintf("主特性「%s」不是因子「%s」的自然主特性", item.PrimaryTraitName, item.SigilName))
	}
	primaryNaturalMax := 15
	if primaryTrait.InternalID == sigil.PrimaryTraitID {
		if levels, levelErr := sg.catalog.RequirePrimaryTraitLevels(sigil); levelErr == nil {
			primaryNaturalMax = highestLevel(naturalSigilLevelsForDefinition(sigil, levels), primaryNaturalMax)
		}
	}
	if item.PrimaryLevel < 1 || item.PrimaryLevel > primaryNaturalMax {
		reasons = append(reasons, fmt.Sprintf("主特性等级 %d 偏离目录自然范围 1 到 %d", item.PrimaryLevel, primaryNaturalMax))
	}

	if item.SecondaryTraitID == "" {
		item.SecondaryTraitName = ""
		item.SecondaryLevel = 0
		if requiresCharacterSigilSecondary(sigil) {
			reasons = append(reasons, "角色因子自然配置通常包含副特性")
		}
	} else {
		secondaryTrait, err := sg.catalog.RequireTrait(item.SecondaryTraitID)
		if err != nil {
			report := newLegalityReport(LegalityImpossible, false, err.Error())
			return item, report, nil
		}
		item.SecondaryTraitName = cnTrait(secondaryTrait.DisplayName)
		if _, err := requireTraitLevels(secondaryTrait, "副特性"); err != nil {
			return item, LegalityReport{}, err
		}
		if err := validateStoredLevel(item.SecondaryLevel, "副特性等级"); err != nil {
			return item, newLegalityReport(LegalityImpossible, false, err.Error()), nil
		}
		secondaryLevels, err := requireTraitLevels(secondaryTrait, "副特性")
		if err != nil {
			return item, LegalityReport{}, err
		}
		secondaryWritableMax := effectCurveMax(secondaryLevels, 15)
		if item.SecondaryLevel > secondaryWritableMax {
			return item, newLegalityReport(LegalityImpossible, false, fmt.Sprintf("副特性 %s 的等级 %d 超过技能效果曲线上限 %d", item.SecondaryTraitName, item.SecondaryLevel, secondaryWritableMax)), nil
		}
		if !supportsGeneratedPlusSigil(sigil) {
			reasons = append(reasons, fmt.Sprintf("因子「%s」自然记录不含副特性", item.SigilName))
		}
		if secondaryTrait.InternalID == primaryTrait.InternalID {
			reasons = append(reasons, fmt.Sprintf("主特性「%s」与副特性「%s」重复，游戏不会自然生成同名双词条", item.PrimaryTraitName, item.SecondaryTraitName))
		}
		allowed, _ := sg.catalog.GetAllowedSecondaryTraits(sigil)
		found := false
		for _, candidate := range allowed {
			if candidate.InternalID == secondaryTrait.InternalID {
				found = true
				break
			}
		}
		if !found {
			reasons = append(reasons, fmt.Sprintf("副特性「%s」不属于因子「%s」的自然组合", item.SecondaryTraitName, item.SigilName))
		}
		if item.SecondaryLevel < 1 || item.SecondaryLevel > 15 {
			reasons = append(reasons, fmt.Sprintf("副特性等级 %d 偏离目录自然范围 1 到 15", item.SecondaryLevel))
		}
	}

	status := LegalityLegal
	if len(reasons) > 0 {
		status = LegalityForced
		reasons = append(reasons, "合规检测仅作提示；确认强制写入后会保留所选值")
	}
	report := newLegalityReport(status, true, reasons...)
	item.LegalityStatus = report.Status
	item.LegalityMessage = report.Message
	return item, report, nil
}

func validateStoredLevel(level int, label string) error {
	if level < 0 || int64(level) > math.MaxInt32 {
		return fmt.Errorf("%s必须在 0 到 %d 之间", label, math.MaxInt32)
	}
	return nil
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
