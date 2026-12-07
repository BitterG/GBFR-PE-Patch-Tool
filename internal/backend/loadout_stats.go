package backend

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"sort"
)

// LoadoutStatContext is the save-backed character/summon context used by the
// loadout editor. BaseHP and BaseATK deliberately retain the save-field names:
// they are not a claim that the final in-combat panel has been reconstructed.
type LoadoutStatContext struct {
	CharaHash             string                  `json:"charaHash"`
	OwnerCode             string                  `json:"ownerCode"`
	CharaUnitID           uint32                  `json:"charaUnitId"`
	Level                 int                     `json:"level"`
	BaseHP                int                     `json:"baseHp"`
	BaseATK               int                     `json:"baseAtk"`
	BaseStun              float64                 `json:"baseStun"`
	BaseStunPanel         float64                 `json:"baseStunPanel"`
	BaseCritRate          float64                 `json:"baseCritRate"`
	PermanentGrowth       LoadoutPermanentGrowth  `json:"permanentGrowth"`
	BaselineHP            int                     `json:"baselineHp"`
	BaselineATK           int                     `json:"baselineAtk"`
	BaselineStun          float64                 `json:"baselineStun"`
	BaselineStunRaw       float64                 `json:"baselineStunRaw"`
	BaselineCritRate      float64                 `json:"baselineCritRate"`
	BaselineDamageCap     float64                 `json:"baselineDamageCap"`
	SummonSystemAvailable bool                    `json:"summonSystemAvailable"`
	SummonSystemState     string                  `json:"summonSystemState"`
	Summons               []LoadoutSummon         `json:"summons"`
	EquippedSummonSlotIDs []uint32                `json:"equippedSummonSlotIds"`
	EquippedSummons       []LoadoutSummon         `json:"equippedSummons"`
	OverLimit             []LoadoutOverLimitBonus `json:"overLimit"`
	Warnings              []string                `json:"warnings"`
}

type LoadoutSummon struct {
	UnitID         uint32  `json:"unitId"`
	SlotID         uint32  `json:"slotId"`
	TypeHash       string  `json:"typeHash"`
	Name           string  `json:"name"`
	MainTraitHash  string  `json:"mainTraitHash"`
	MainTraitName  string  `json:"mainTraitName"`
	MainTraitLevel int     `json:"mainTraitLevel"`
	SubParamHash   string  `json:"subParamHash"`
	SubParamName   string  `json:"subParamName"`
	SubParamLevel  int     `json:"subParamLevel"`
	SubParamValue  float64 `json:"subParamValue"`
	SubParamUnit   string  `json:"subParamUnit"`
	Rank           int     `json:"rank"`
}

type LoadoutOverLimitBonus struct {
	Index         int     `json:"index"`
	UnitID        uint32  `json:"unitId"`
	AttributeHash string  `json:"attributeHash"`
	Name          string  `json:"name"`
	Level         int     `json:"level"`
	Value         float64 `json:"value"`
	RawValue      float64 `json:"rawValue"`
	DisplayScale  float64 `json:"displayScale"`
	Unit          string  `json:"unit"`
}

type summonStatCatalog struct {
	types map[uint32]SummonOption
	main  map[uint32]SummonOption
	sub   map[uint32]SummonOption
}

func loadSummonStatCatalog() (*summonStatCatalog, error) {
	var types summonTypeFile
	var skills summonSkillFile
	var subs summonSubParamFile
	if err := json.Unmarshal(summonTypesJSON, &types); err != nil {
		return nil, fmt.Errorf("解析召唤石名称目录失败: %w", err)
	}
	if err := json.Unmarshal(summonSkillsJSON, &skills); err != nil {
		return nil, fmt.Errorf("解析召唤石加护目录失败: %w", err)
	}
	if err := json.Unmarshal(summonSubParamsJSON, &subs); err != nil {
		return nil, fmt.Errorf("解析召唤石副参数目录失败: %w", err)
	}
	catalog := &summonStatCatalog{
		types: make(map[uint32]SummonOption, len(types.Summons)),
		main:  make(map[uint32]SummonOption, len(skills.Skills)),
		sub:   make(map[uint32]SummonOption, len(subs.SubParams)),
	}
	for _, item := range types.Summons {
		hash, err := ParseHashHex(item.Hash)
		if err != nil {
			continue
		}
		catalog.types[hash] = SummonOption{Hash: hash, Name: item.DisplayName, Cost: item.Cost, TypeName: item.TypeName}
	}
	for _, item := range skills.Skills {
		hash, err := ParseHashHex(item.Hash)
		if err != nil {
			continue
		}
		catalog.main[hash] = SummonOption{Hash: hash, Name: item.DisplayName, MaxLevel: item.MaxLevel}
	}
	for _, item := range subs.SubParams {
		hash, err := ParseHashHex(item.Hash)
		if err != nil {
			continue
		}
		catalog.sub[hash] = SummonOption{
			Hash: hash, Name: item.DisplayName, MaxLevel: item.MaxLevel,
			IsPercent: item.IsPercent, Values: item.Values,
		}
	}
	return catalog, nil
}

func uintUnitExact(data *SaveDataBinary, idType, unitID uint32) (*UIntSaveDataUnit, bool) {
	if data == nil {
		return nil, false
	}
	for i := range data.UIntTable {
		unit := &data.UIntTable[i]
		if unit.IDType == idType && unit.UnitID == unitID {
			return unit, true
		}
	}
	return nil, false
}

func intUnitExact(data *SaveDataBinary, idType, unitID uint32) (*IntSaveDataUnit, bool) {
	if data == nil {
		return nil, false
	}
	for i := range data.IntTable {
		unit := &data.IntTable[i]
		if unit.IDType == idType && unit.UnitID == unitID {
			return unit, true
		}
	}
	return nil, false
}

func floatUnitExact(data *SaveDataBinary, idType, unitID uint32) (*FloatSaveDataUnit, bool) {
	if data == nil {
		return nil, false
	}
	for i := range data.FloatTable {
		unit := &data.FloatTable[i]
		if unit.IDType == idType && unit.UnitID == unitID {
			return unit, true
		}
	}
	return nil, false
}

func uintUnitsByType(data *SaveDataBinary, idType uint32) []UIntSaveDataUnit {
	if data == nil {
		return nil
	}
	result := make([]UIntSaveDataUnit, 0)
	for _, unit := range data.UIntTable {
		if unit.IDType == idType {
			result = append(result, unit)
		}
	}
	return result
}

func uintUnitMap(data *SaveDataBinary, idType uint32) map[uint32]UIntSaveDataUnit {
	result := map[uint32]UIntSaveDataUnit{}
	for _, unit := range uintUnitsByType(data, idType) {
		if _, exists := result[unit.UnitID]; !exists {
			result[unit.UnitID] = unit
		}
	}
	return result
}

func intUnitMap(data *SaveDataBinary, idType uint32) map[uint32]IntSaveDataUnit {
	result := map[uint32]IntSaveDataUnit{}
	if data == nil {
		return result
	}
	for _, unit := range data.IntTable {
		if unit.IDType == idType {
			if _, exists := result[unit.UnitID]; !exists {
				result[unit.UnitID] = unit
			}
		}
	}
	return result
}

func requireIntScalar(data *SaveDataBinary, idType, unitID uint32, label string) (int, error) {
	unit, ok := intUnitExact(data, idType, unitID)
	if !ok || len(unit.ValueData) != 1 {
		return 0, fmt.Errorf("存档缺少角色 %d 的 %d %s 标量", unitID, idType, label)
	}
	return int(unit.ValueData[0]), nil
}

func requireFloatScalar(data *SaveDataBinary, idType, unitID uint32, label string) (float64, error) {
	unit, ok := floatUnitExact(data, idType, unitID)
	if !ok || len(unit.ValueData) != 1 {
		return 0, fmt.Errorf("存档缺少角色 %d 的 %d %s 标量", unitID, idType, label)
	}
	return float64(unit.ValueData[0]), nil
}

func hashText(hash uint32) string { return fmt.Sprintf("%08X", hash) }

func appendWarning(warnings *[]string, format string, args ...any) {
	*warnings = append(*warnings, fmt.Sprintf(format, args...))
}

func readSummonInventory(data *SaveDataBinary, catalog *summonStatCatalog, warnings *[]string) []LoadoutSummon {
	types := uintUnitMap(data, 1457)
	traits := uintUnitMap(data, 1458)
	levels := intUnitMap(data, 1459)
	ranks := uintUnitMap(data, 1460)
	bySlot := map[uint32]bool{}
	result := make([]LoadoutSummon, 0)

	// Use the typed FlatBuffers table here. A raw byte scan of 1457 has been
	// observed to produce false-positive records in real saves.
	for _, slotUnit := range uintUnitsByType(data, 1456) {
		if len(slotUnit.ValueData) != 1 {
			appendWarning(warnings, "召唤石实例 %d 的 1456 不是标量，已忽略", slotUnit.UnitID)
			continue
		}
		slotID := slotUnit.ValueData[0]
		if slotID == 0 || slotID == EmptyHash {
			continue
		}
		if bySlot[slotID] {
			appendWarning(warnings, "召唤石 SlotID %d 重复，后续实例已忽略", slotID)
			continue
		}
		bySlot[slotID] = true

		typeUnit, typeOK := types[slotUnit.UnitID]
		traitUnit, traitOK := traits[slotUnit.UnitID]
		levelUnit, levelOK := levels[slotUnit.UnitID]
		rankUnit, rankOK := ranks[slotUnit.UnitID]
		if !typeOK || len(typeUnit.ValueData) != 1 || !traitOK || len(traitUnit.ValueData) != 2 ||
			!levelOK || len(levelUnit.ValueData) != 2 || !rankOK || len(rankUnit.ValueData) != 1 {
			appendWarning(warnings, "召唤石 SlotID %d 的 1457..1460 联表不完整，已忽略", slotID)
			continue
		}
		typeHash := typeUnit.ValueData[0]
		if typeHash == 0 || typeHash == EmptyHash || typeHash == summonInvalidTypeHash {
			appendWarning(warnings, "召唤石 SlotID %d 没有有效类型，已忽略", slotID)
			continue
		}
		if levelUnit.ValueData[0] < 0 || levelUnit.ValueData[1] < 0 {
			appendWarning(warnings, "召唤石 SlotID %d 的效果等级为负数，不参与数值模拟", slotID)
		}

		mainHash, subHash := traitUnit.ValueData[0], traitUnit.ValueData[1]
		summon := LoadoutSummon{
			UnitID: slotUnit.UnitID, SlotID: slotID,
			TypeHash: hashText(typeHash), MainTraitHash: hashText(mainHash), SubParamHash: hashText(subHash),
			MainTraitLevel: int(levelUnit.ValueData[0]), SubParamLevel: int(levelUnit.ValueData[1]),
			Rank: int(rankUnit.ValueData[0]),
		}
		if option, ok := catalog.types[typeHash]; ok {
			summon.Name = option.Name
		} else {
			appendWarning(warnings, "召唤石 SlotID %d 的类型 %s 不在内置目录中", slotID, summon.TypeHash)
		}
		if option, ok := catalog.main[mainHash]; ok {
			summon.MainTraitName = option.Name
		} else if mainHash != 0 && mainHash != EmptyHash {
			appendWarning(warnings, "召唤石 SlotID %d 的主加护 %s 不在内置目录中", slotID, summon.MainTraitHash)
		}
		if option, ok := catalog.sub[subHash]; ok {
			summon.SubParamName = option.Name
			// 1459 stores a zero-based level index for summon sub parameters.
			if summon.SubParamLevel >= 0 && summon.SubParamLevel < len(option.Values) {
				if option.IsPercent {
					summon.SubParamUnit = "pct"
				} else {
					summon.SubParamUnit = "flat"
				}
				summon.SubParamValue = option.Values[summon.SubParamLevel]
			} else {
				appendWarning(warnings, "召唤石 SlotID %d 的副参数等级 %d 超出目录范围", slotID, summon.SubParamLevel)
			}
		} else if subHash != 0 && subHash != EmptyHash {
			appendWarning(warnings, "召唤石 SlotID %d 的副参数 %s 不在内置目录中", slotID, summon.SubParamHash)
		}
		result = append(result, summon)
	}

	sort.Slice(result, func(i, j int) bool { return result[i].SlotID < result[j].SlotID })
	return result
}

func classifyLoadoutSummonSystem(inventory []LoadoutSummon, equipped []uint32, equippedFieldPresent bool) (bool, string) {
	if len(inventory) > 0 {
		return true, "available"
	}
	for _, slotID := range equipped {
		if slotID != 0 && slotID != EmptyHash {
			return true, "available_incomplete_inventory"
		}
	}
	if equippedFieldPresent {
		return false, "not_unlocked_or_uninitialized"
	}
	return false, "field_absent_pre_dlc"
}

func normalizeLoadoutSimulationSummonSlots(slotIDs []uint32) ([]uint32, bool, error) {
	if len(slotIDs) > 4 {
		return nil, false, fmt.Errorf("召唤石最多选择 4 个")
	}
	result := make([]uint32, 0, len(slotIDs))
	seen := make(map[uint32]bool, len(slotIDs))
	sparse := false
	for _, slotID := range slotIDs {
		if slotID == 0 || slotID == EmptyHash {
			sparse = true
			continue
		}
		if seen[slotID] {
			return nil, sparse, fmt.Errorf("召唤石 SlotID %d 重复", slotID)
		}
		seen[slotID] = true
		result = append(result, slotID)
	}
	return result, sparse, nil
}

type overLimitDefinition struct {
	name   string
	unit   string
	values [10]float64
}

var overLimitDefinitions = func() map[uint32]overLimitDefinition {
	definitions := make(map[uint32]overLimitDefinition, len(overLimitCatalog))
	for hash, entry := range overLimitCatalog {
		definitions[hash] = overLimitDefinition{name: entry.name, unit: entry.unit, values: entry.values}
	}
	return definitions
}()

func readOverLimit(data *SaveDataBinary, charaUnitID uint32, warnings *[]string) ([]LoadoutOverLimitBonus, error) {
	result := make([]LoadoutOverLimitBonus, 0, 4)
	if charaUnitID < 10000 {
		return nil, fmt.Errorf("角色 UnitID %d 不能映射到 1606/1607 极限加成槽", charaUnitID)
	}
	base := uint32(10000000) + (charaUnitID-10000)*1000
	for index := 0; index < 4; index++ {
		unitID := base + uint32(index)
		attribute, attributeOK := uintUnitExact(data, 1606, unitID)
		level, levelOK := intUnitExact(data, 1607, unitID)
		if !attributeOK || len(attribute.ValueData) != 1 || !levelOK || len(level.ValueData) != 1 {
			appendWarning(warnings, "极限加成槽 %d（UnitID %d）的 1606/1607 不完整", index+1, unitID)
			continue
		}
		hash := attribute.ValueData[0]
		levelBit := level.ValueData[0]
		if levelBit == 0 {
			if hash != 0 && hash != EmptyHash {
				appendWarning(warnings, "极限加成槽 %d 有属性 %s 但等级为空", index+1, hashText(hash))
			}
			continue
		}
		if levelBit < 0 || levelBit > 0x200 || (uint32(levelBit)&(uint32(levelBit)-1)) != 0 {
			return nil, fmt.Errorf("1607 UnitID %d 必须是单 bit 且不超过 0x200，实际 0x%X", unitID, uint32(levelBit))
		}
		levelNumber := bits.TrailingZeros32(uint32(levelBit)) + 1
		definition, ok := overLimitCatalog[hash]
		if !ok {
			appendWarning(warnings, "极限加成槽 %d 的属性 %s 不在已审计目录中，已忽略", index+1, hashText(hash))
			continue
		}
		rawValue := definition.values[levelNumber-1]
		displayScale := 1.0
		value := rawValue
		if definition.name == "昏厥值" {
			displayScale = legacyMasteryStunPanelScale
			value = rawValue * displayScale
		}
		result = append(result, LoadoutOverLimitBonus{
			Index: index, UnitID: unitID, AttributeHash: hashText(hash), Name: definition.name,
			Level: levelNumber, Value: value, RawValue: rawValue, DisplayScale: displayScale, Unit: definition.unit,
		})
	}
	return result, nil
}

// LoadoutStatContext reads character base fields, the complete summon
// inventory, equipped summon order, and the character's four over-limit slots.
func (a *App) LoadoutStatContext(path, charaHex string) (*LoadoutStatContext, error) {
	parsed, err := LoadSaveFile(path)
	if err != nil {
		return nil, err
	}
	editableSave, err := LoadSave(path)
	if err != nil {
		return nil, err
	}
	return a.loadoutStatContextFromLoaded(path, charaHex, parsed, editableSave, true)
}

func (a *App) loadoutStatContextFromLoaded(path, charaHex string, parsed *SaveGameFile, editableSave *SaveData, allowRuntime bool) (*LoadoutStatContext, error) {
	charaHash, err := ParseHashHex(charaHex)
	if err != nil {
		return nil, fmt.Errorf("角色 hash 无效: %w", err)
	}
	if parsed == nil {
		return nil, fmt.Errorf("存档解析结果不能为空")
	}
	if parsed.SlotData == nil {
		return nil, fmt.Errorf("存档没有 SlotData")
	}
	data := parsed.SlotData

	var charaUnitID uint32
	found := false
	for _, unit := range uintUnitsByType(data, 1301) {
		if len(unit.ValueData) == 1 && unit.ValueData[0] == charaHash {
			charaUnitID = unit.UnitID
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("存档里找不到角色 %08X", charaHash)
	}
	level, err := requireIntScalar(data, 1308, charaUnitID, "Level")
	if err != nil {
		return nil, err
	}
	baseHP, err := requireIntScalar(data, 1309, charaUnitID, "BaseHP")
	if err != nil {
		return nil, err
	}
	baseATK, err := requireIntScalar(data, 1310, charaUnitID, "BaseATK")
	if err != nil {
		return nil, err
	}
	baseStun, err := requireFloatScalar(data, 1312, charaUnitID, "BaseStun")
	if err != nil {
		return nil, err
	}
	baseCritRate, err := requireIntScalar(data, 1313, charaUnitID, "BaseCritRate")
	if err != nil {
		return nil, err
	}
	catalog, err := loadSummonStatCatalog()
	if err != nil {
		return nil, err
	}
	context := &LoadoutStatContext{
		CharaHash: hashText(charaHash), CharaUnitID: charaUnitID,
		Level: level, BaseHP: baseHP, BaseATK: baseATK,
		BaseStun: baseStun, BaseStunPanel: baseStun * legacyMasteryStunPanelScale, BaseCritRate: float64(baseCritRate),
	}
	context.PermanentGrowth, err = readLoadoutPermanentGrowth(data, charaHash, charaUnitID, &context.Warnings)
	if err != nil {
		return nil, err
	}
	if editableSave == nil {
		return nil, fmt.Errorf("存档编辑视图不能为空")
	}
	if _, err := loadProgressionCatalog(); err != nil {
		return nil, err
	}
	index := buildLoadoutIndex(editableSave)
	context.OwnerCode = index.deriveOwnerCode(editableSave, charaHash)
	if context.OwnerCode == "" {
		appendWarning(&context.Warnings, "角色 %08X 的目录代码无法由配装专精/武器双源确定，常驻角色强化暂不估算", charaHash)
	} else {
		inventory := progressionInventory(editableSave, path)
		context.PermanentGrowth.LegacyMastery, err = deriveLegacyMasteryGrowth(
			context.OwnerCode,
			context.PermanentGrowth.LegacyProgress,
			legacyMasteryWeaponStates(inventory, context.OwnerCode),
		)
		if err != nil {
			return nil, err
		}
	}
	legacy := context.PermanentGrowth.LegacyMastery.Total
	context.BaselineHP = context.BaseHP + context.PermanentGrowth.FateHP + context.PermanentGrowth.MasterHP + int(legacy.HP)
	context.BaselineATK = context.BaseATK + context.PermanentGrowth.FateATK + context.PermanentGrowth.MasterATK + int(legacy.Attack)
	context.BaselineStunRaw = context.BaseStun + legacy.StunRaw
	context.BaselineStun = context.BaselineStunRaw * legacyMasteryStunPanelScale
	context.BaselineCritRate = context.BaseCritRate + legacy.CritRate
	context.BaselineDamageCap = context.PermanentGrowth.MasterDamageCap
	context.Summons = readSummonInventory(data, catalog, &context.Warnings)

	equippedFieldPresent := false
	if equipped, ok := uintUnitExact(data, 1451, 0); ok {
		equippedFieldPresent = true
		count := len(equipped.ValueData)
		if count > 4 {
			appendWarning(&context.Warnings, "1451 有 %d 个值，只读取前 4 个", count)
			count = 4
		}
		context.EquippedSummonSlotIDs = append([]uint32(nil), equipped.ValueData[:count]...)
	} else {
		appendWarning(&context.Warnings, "存档尚未建立召唤石配置字段；按未开启系统处理，不参与配装预览")
	}
	context.SummonSystemAvailable, context.SummonSystemState = classifyLoadoutSummonSystem(context.Summons, context.EquippedSummonSlotIDs, equippedFieldPresent)
	if !context.SummonSystemAvailable && equippedFieldPresent {
		appendWarning(&context.Warnings, "召唤石系统未开启或尚未初始化；空槽不会再作为非法 SlotID 报错")
	}
	bySlot := make(map[uint32]LoadoutSummon, len(context.Summons))
	for _, summon := range context.Summons {
		bySlot[summon.SlotID] = summon
	}
	for _, slotID := range context.EquippedSummonSlotIDs {
		if slotID == 0 || slotID == EmptyHash {
			continue
		}
		if summon, ok := bySlot[slotID]; ok {
			context.EquippedSummons = append(context.EquippedSummons, summon)
		} else {
			appendWarning(&context.Warnings, "1451 引用了悬空召唤石 SlotID %d", slotID)
		}
	}
	context.OverLimit, err = readOverLimit(data, charaUnitID, &context.Warnings)
	if err != nil {
		return nil, err
	}
	if allowRuntime {
		if observed, runtimeErr := loadoutRuntimeCharacterGrowth(charaHash); runtimeErr == nil {
			context.Level = observed.Level
			context.BaseHP = observed.BaseHP
			context.BaseATK = observed.BaseATK
			context.BaseStun = observed.BaseStun
			context.BaseStunPanel = observed.BaseStun * legacyMasteryStunPanelScale
			context.BaseCritRate = observed.BaseCritRate
			context.PermanentGrowth.MasterHP = observed.MasterHP
			context.PermanentGrowth.MasterATK = observed.MasterATK
			context.PermanentGrowth.FateHP = observed.FateHP
			context.PermanentGrowth.FateATK = observed.FateATK
			context.PermanentGrowth.RuntimeObserved = true
			context.PermanentGrowth.StableReads = 3
			context.PermanentGrowth.Evidence = "runtime-2.0.2-character-growth-three-stable-reads"
			legacy := &context.PermanentGrowth.LegacyMastery
			legacy.Total = legacyMasteryFromRuntimeAggregate(observed.Permanent, context.OverLimit)
			legacy.Complete = true
			legacy.RuntimeObserved = true
			legacy.StableReads = 3
			legacy.Evidence = "runtime-2.0.2-three-stable-reads-minus-overlimit"
			context.BaselineHP = context.BaseHP + context.PermanentGrowth.FateHP + context.PermanentGrowth.MasterHP + int(legacy.Total.HP)
			context.BaselineATK = context.BaseATK + context.PermanentGrowth.FateATK + context.PermanentGrowth.MasterATK + int(legacy.Total.Attack)
			context.BaselineStunRaw = context.BaseStun + legacy.Total.StunRaw
			context.BaselineStun = context.BaselineStunRaw * legacyMasteryStunPanelScale
			context.BaselineCritRate = context.BaseCritRate + legacy.Total.CritRate
		}
	}
	if context.OwnerCode != "" && !context.PermanentGrowth.LegacyMastery.Complete {
		appendWarning(&context.Warnings,
			"角色强化四页进度 %d/%d 尚不能由存档标量还原逐节点选择；未把候选值伪装成最终值",
			context.PermanentGrowth.LegacyMastery.SaveProgress,
			context.PermanentGrowth.LegacyMastery.RequiredProgress,
		)
	}
	return context, nil
}
