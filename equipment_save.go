package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"gbfrPlayerInfoEdit/internal/backend"
)

type EquippedTrait struct {
	Hash  uint32 `json:"hash"`
	Level int    `json:"level"`
}

type EquippedItem struct {
	Character uint32          `json:"character"`
	Slot      int             `json:"slot"`
	SlotID    uint32          `json:"slotId"`
	Weapon    uint32          `json:"weapon"`
	Hash      uint32          `json:"hash"`
	Level     int             `json:"level"`
	Traits    []EquippedTrait `json:"traits"`
}

type EquipmentFile struct {
	Revision string            `json:"revision"`
	Items    []EquippedItem    `json:"items"`
	Names    map[string]string `json:"names,omitempty"`
}

type equipmentKey struct {
	kind uint32
	unit uint32
}

type equipmentIndex map[equipmentKey][]uint32

func (index equipmentIndex) scalar(kind, unit uint32) uint32 {
	if values := index[equipmentKey{kind, unit}]; len(values) == 1 {
		return values[0]
	}
	return 0
}

func indexEquipment(data *SaveDataBinary) (equipmentIndex, error) {
	index := make(equipmentIndex)
	for _, entry := range data.UIntTable {
		switch entry.IDType {
		case SaveID_CharacterID, 1402, 1403, GemSlotIDType, GemIDType, GemWornByIDType, TraitHashIDType, 2802, SaveID_WeaponID, 2816:
			key := equipmentKey{entry.IDType, entry.UnitID}
			if _, exists := index[key]; exists {
				return nil, fmt.Errorf("存档中存在重复字段 %v", key)
			}
			index[key] = entry.ValueData
		}
	}
	for _, entry := range data.IntTable {
		if entry.IDType != GemLevelIDType && entry.IDType != TraitLevelIDType {
			continue
		}
		key := equipmentKey{entry.IDType, entry.UnitID}
		if _, exists := index[key]; exists || len(entry.ValueData) != 1 {
			return nil, fmt.Errorf("等级字段异常 %v", key)
		}
		index[key] = []uint32{uint32(entry.ValueData[0])}
	}
	return index, nil
}

func (index equipmentIndex) resolve(slotKind, itemKind, slotID uint32) (uint32, error) {
	var found uint32
	for key, values := range index {
		if key.kind != slotKind || len(values) != 1 || values[0] != slotID {
			continue
		}
		if hash := index.scalar(itemKind, key.unit); hash == 0 || hash == EmptyHash {
			continue
		}
		if found != 0 {
			return 0, fmt.Errorf("装备编号 %d 不唯一", slotID)
		}
		found = key.unit
	}
	if found == 0 {
		return 0, fmt.Errorf("找不到装备编号 %d", slotID)
	}
	return found, nil
}

func (index equipmentIndex) traits(base uint32, count int) []EquippedTrait {
	traits := make([]EquippedTrait, count)
	for position := range traits {
		unit := base + uint32(position)
		traits[position] = EquippedTrait{index.scalar(TraitHashIDType, unit), int(index.scalar(TraitLevelIDType, unit))}
	}
	return traits
}

func readEquipmentFile(path string, character uint32) (*SaveData, EquipmentFile, equipmentIndex, error) {
	var result EquipmentFile
	if characterNameByHash[character] == "" {
		return nil, result, nil, fmt.Errorf("请选择角色")
	}
	save, err := LoadSave(path)
	if err != nil {
		return nil, result, nil, err
	}
	slot := save.slotSpan()
	checksum := sha256.Sum256(slot)
	if err := fixSlotDataHash(slot); err != nil || checksum != sha256.Sum256(slot) {
		return nil, result, nil, fmt.Errorf("存档校验失败，请选择完整的游戏存档")
	}
	data, err := parseSaveDataBinary(slot)
	if err != nil {
		return nil, result, nil, err
	}
	index, err := indexEquipment(data)
	if err != nil {
		return nil, result, nil, err
	}
	var owner uint32
	for unit := firstCharacterSlot; unit < firstCharacterSlot+maxCharacterSlots; unit++ {
		if index.scalar(SaveID_CharacterID, unit) == character {
			if owner != 0 {
				return nil, result, nil, fmt.Errorf("角色记录不唯一")
			}
			owner = unit
		}
	}
	refs := index[equipmentKey{1403, owner}]
	if owner == 0 || len(refs) != 13 {
		return nil, result, nil, fmt.Errorf("未找到该角色的装备栏")
	}
	result.Revision = fmt.Sprintf("%x", sha256.Sum256(save.data))
	for position, id := range refs[:12] {
		if id == 0 || id == EmptyHash {
			continue
		}
		unit, err := index.resolve(GemSlotIDType, GemIDType, id)
		if err != nil {
			return nil, result, nil, err
		}
		if unit < GemSlotBaseID || unit >= 40000 || index.scalar(GemWornByIDType, unit) != character {
			return nil, result, nil, fmt.Errorf("第 %d 槽因子归属不一致", position+1)
		}
		result.Items = append(result.Items, EquippedItem{
			Character: character, Slot: position + 1, SlotID: id,
			Hash: index.scalar(GemIDType, unit), Level: int(index.scalar(GemLevelIDType, unit)),
			Traits: index.traits(TraitSlotBase+(unit-GemSlotBaseID)*100, 2),
		})
	}
	weaponID := index.scalar(1402, owner)
	if weaponID != 0 && weaponID != EmptyHash {
		unit, err := index.resolve(2802, SaveID_WeaponID, weaponID)
		if err != nil || unit < 40000 || unit >= 50000 {
			return nil, result, nil, fmt.Errorf("无法确认当前武器编号 %d", weaponID)
		}
		if stone := index.scalar(2816, unit); stone != 0 && stone != EmptyHash {
			result.Items = append(result.Items, EquippedItem{
				Character: character, SlotID: weaponID, Weapon: index.scalar(SaveID_WeaponID, unit),
				Hash: stone, Traits: index.traits(130000000+(unit-40000)*100, 3),
			})
		}
	}
	result.Names = resolveEquipmentNames(result.Items)
	return save, result, index, nil
}

func resolveEquipmentNames(items []EquippedItem) map[string]string {
	if len(items) == 0 {
		return nil
	}
	cat, _ := LoadCatalog()
	wcat, _ := LoadWrightstoneCatalog()
	zh := useChinese()
	names := make(map[string]string)
	put := func(hash uint32, name string) {
		if hash == 0 || hash == EmptyHash || name == "" {
			return
		}
		names[fmt.Sprintf("0x%08X", hash)] = name
	}
	for _, item := range items {
		if item.Weapon != 0 {
			if wcat != nil {
				if stone := wcat.LookupWrightstoneByHash(item.Hash); stone != nil {
					put(item.Hash, cnWrightstone(stone.DisplayName))
				}
			}
			if _, ok := names[fmt.Sprintf("0x%08X", item.Hash)]; !ok {
				if en := backend.LookupWrightstoneHashEN(item.Hash); en != "" {
					put(item.Hash, cnWrightstone(en))
				}
			}
			for _, tr := range item.Traits {
				if wcat != nil {
					if def := wcat.LookupTraitByHash(tr.Hash); def != nil {
						put(tr.Hash, cnWrightstoneTrait(def.DisplayName))
						continue
					}
				}
				put(tr.Hash, backend.LookupRuntimeHashName(tr.Hash, zh))
			}
			continue
		}
		if cat != nil {
			if sigil := cat.LookupSigilByHash(item.Hash); sigil != nil {
				put(item.Hash, displaySigilName(sigil))
			}
		}
		if _, ok := names[fmt.Sprintf("0x%08X", item.Hash)]; !ok {
			put(item.Hash, backend.LookupRuntimeHashName(item.Hash, zh))
		}
		for _, tr := range item.Traits {
			if cat != nil {
				if def := cat.LookupTraitByHash(tr.Hash); def != nil {
					put(tr.Hash, cnTrait(def.DisplayName))
					continue
				}
			}
			put(tr.Hash, backend.LookupRuntimeHashName(tr.Hash, zh))
		}
	}
	return names
}

func (a *App) SigilEquipmentCharacters() map[string]string {
	names := make(map[string]string, len(characterNameByHash))
	for hash, name := range characterNameByHash {
		names[fmt.Sprintf("%08X", hash)] = name
	}
	return names
}

func (a *App) EquipmentOpen(path string, character uint32) (EquipmentFile, error) {
	_, result, _, err := readEquipmentFile(path, character)
	return result, err
}

func validateEquippedSigil(item EquippedItem) error {
	if len(item.Traits) != 2 {
		return fmt.Errorf("需要两个因子词条槽")
	}
	catalog, err := LoadCatalog()
	if err != nil {
		return err
	}
	sigil := catalog.LookupSigilByHash(item.Hash)
	primary := catalog.LookupTraitByHash(item.Traits[0].Hash)
	if sigil == nil || primary == nil || primary.InternalID != sigil.PrimaryTraitID {
		return fmt.Errorf("因子与主词条不匹配")
	}
	queue := QueueItem{SigilID: sigil.InternalID, Quantity: 1, Level: item.Level, PrimaryLevel: item.Traits[0].Level}
	second := item.Traits[1]
	if second.Hash != EmptyHash {
		trait := catalog.LookupTraitByHash(second.Hash)
		if trait == nil || second.Hash == item.Traits[0].Hash {
			return fmt.Errorf("副词条无效或重复")
		}
		queue.SecondaryTraitID, queue.SecondaryLevel = trait.InternalID, second.Level
	} else if second.Level != 0 {
		return fmt.Errorf("空词条等级必须为零")
	}
	generator := NewSigilGen()
	generator.catalog = catalog
	return generator.AddToQueue(queue)
}

func validateEquippedStone(current, item EquippedItem) error {
	if len(item.Traits) != 3 || item.Level != 0 {
		return fmt.Errorf("祝福需要三个词条槽")
	}
	catalog, err := LoadWrightstoneCatalog()
	if err != nil {
		return err
	}
	if item.Hash != current.Hash && catalog.LookupWrightstoneByHash(item.Hash) == nil {
		return fmt.Errorf("未知祝福类型")
	}
	for position, trait := range item.Traits {
		if trait == current.Traits[position] {
			continue
		}
		definition := catalog.LookupTraitByHash(trait.Hash)
		if definition == nil {
			return fmt.Errorf("第 %d 个祝福词条无效", position+1)
		}
		if err := validateWrightstoneTraitLevel(definition, trait.Level, "祝福"); err != nil {
			return err
		}
	}
	return nil
}

func editEquippedItem(save *SaveData, index equipmentIndex, current, item EquippedItem) error {
	changes := make(map[equipmentKey]uint32)
	var base uint32
	if item.Weapon != 0 {
		unit, err := index.resolve(2802, SaveID_WeaponID, item.SlotID)
		if err != nil {
			return err
		}
		if err := validateEquippedStone(current, item); err != nil {
			return err
		}
		base = 130000000 + (unit-40000)*100
		changes[equipmentKey{2816, unit}] = item.Hash
	} else {
		unit, err := index.resolve(GemSlotIDType, GemIDType, item.SlotID)
		if err != nil {
			return err
		}
		if err := validateEquippedSigil(item); err != nil {
			return err
		}
		base = TraitSlotBase + (unit-GemSlotBaseID)*100
		changes[equipmentKey{GemIDType, unit}] = item.Hash
		changes[equipmentKey{GemLevelIDType, unit}] = uint32(item.Level)
	}
	for position, trait := range item.Traits {
		changes[equipmentKey{TraitHashIDType, base + uint32(position)}] = trait.Hash
		changes[equipmentKey{TraitLevelIDType, base + uint32(position)}] = uint32(trait.Level)
	}
	slot := save.slotSpan()
	for key, value := range changes {
		field := uint32(7)
		if key.kind == TraitLevelIDType || key.kind == GemLevelIDType {
			field = 6
		}
		offsets, err := flatBufferUIntValueOffsets(slot, field, key.kind, key.unit)
		if err != nil || len(offsets) != 1 || binary.LittleEndian.Uint32(slot[offsets[0]:]) != index.scalar(key.kind, key.unit) {
			return fmt.Errorf("无法确认装备字段 %v", key)
		}
		binary.LittleEndian.PutUint32(slot[offsets[0]:], value)
	}
	return fixSlotDataHash(slot)
}

func (a *App) EquipmentExport(path, output, revision string, item EquippedItem) error {
	if !strings.EqualFold(filepath.Ext(output), ".dat") {
		return fmt.Errorf("请指定新的 .dat 文件")
	}
	save, before, index, err := readEquipmentFile(path, item.Character)
	if err != nil {
		return err
	}
	if revision != before.Revision {
		return fmt.Errorf("存档已变化，请重新读取")
	}
	found := false
	for position, current := range before.Items {
		if current.Slot == item.Slot && current.SlotID == item.SlotID && current.Weapon == item.Weapon {
			if reflect.DeepEqual(current, item) {
				return fmt.Errorf("装备没有变化")
			}
			if err := editEquippedItem(save, index, current, item); err != nil {
				return err
			}
			before.Items[position] = item
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("装备槽已变化")
	}
	file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("无法新建文件，不允许覆盖已有存档：%w", err)
	}
	_, writeErr := file.Write(save.data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return fmt.Errorf("写入副本失败：%v / %v", writeErr, closeErr)
	}
	_, after, _, err := readEquipmentFile(output, item.Character)
	if err != nil || !reflect.DeepEqual(before.Items, after.Items) || after.Revision != fmt.Sprintf("%x", sha256.Sum256(save.data)) {
		return fmt.Errorf("副本回读校验失败，请勿使用此文件")
	}
	return nil
}
