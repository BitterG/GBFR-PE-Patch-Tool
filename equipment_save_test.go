package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func testEquipmentCopy(test *testing.T, weapon, replace bool) {
	sample := os.Getenv("GBFR_TEST_SAVE")
	if sample == "" {
		test.Skip("GBFR_TEST_SAVE is not set")
	}
	original, err := os.ReadFile(sample)
	if err != nil {
		test.Fatal(err)
	}
	dir := test.TempDir()
	input := filepath.Join(dir, "source.dat")
	if err := os.WriteFile(input, original, 0600); err != nil {
		test.Fatal(err)
	}
	app := &App{}
	for character, name := range characterNameByHash {
		view, err := app.EquipmentOpen(input, character)
		if err != nil {
			test.Log(name, err)
			continue
		}
		for _, item := range view.Items {
			if (item.Weapon != 0) != weapon {
				continue
			}
			previous := item.Traits[0].Level
			item.Traits = append([]EquippedTrait(nil), item.Traits...)
			if replace {
				changed := false
				for _, other := range view.Items {
					if !weapon && other.Weapon == 0 && other.Hash != item.Hash && validateEquippedSigil(other) == nil {
						item.Hash, item.Level, item.Traits = other.Hash, other.Level, other.Traits
						changed = true
						break
					}
				}
				if weapon {
					catalog, err := LoadWrightstoneCatalog()
					if err != nil {
						test.Fatal(err)
					}
					for _, stone := range catalog.Wrightstones {
						hash, _ := ParseHashHex(stone.Hash)
						first, err := catalog.RequireTrait(stone.DefaultTraitID)
						if err != nil || hash == item.Hash {
							continue
						}
						trait, _ := ParseHashHex(first.Hash)
						levels, err := requireWrightstoneTraitLevels(first)
						if err == nil && trait != item.Traits[0].Hash {
							item.Hash = hash
							item.Traits[0] = EquippedTrait{trait, levels[0]}
							changed = true
							break
						}
					}
				}
				if !changed {
					continue
				}
			} else {
				item.Traits[0].Level = previous - 1
			}
			if item.Traits[0].Level < 1 {
				continue
			}
			output := filepath.Join(dir, "edited.dat")
			if err := app.EquipmentExport(input, output, "stale", item); err == nil {
				test.Fatal("accepted stale input")
			}
			wrongSlot := item
			wrongSlot.SlotID = 0
			if err := app.EquipmentExport(input, output, view.Revision, wrongSlot); err == nil {
				test.Fatal("accepted wrong slot")
			}
			invalid := item
			invalid.Traits = nil
			if err := app.EquipmentExport(input, output, view.Revision, invalid); err == nil {
				test.Fatal("accepted missing traits")
			}
			if err := app.EquipmentExport(input, output, view.Revision, item); err != nil {
				test.Log(err)
				continue
			}
			if err := app.EquipmentExport(input, output, view.Revision, item); err == nil {
				test.Fatal("overwrote existing output")
			}
			source, err := os.ReadFile(input)
			if err != nil || !bytes.Equal(original, source) {
				test.Fatal("input changed")
			}
			edited, err := os.ReadFile(output)
			if err != nil || len(edited) != len(original) {
				test.Fatal("invalid output length")
			}
			differences := 0
			for index, value := range edited {
				if original[index] != value {
					differences++
				}
			}
			if differences < 1 || differences > 36 {
				test.Fatal("unexpected number of bytes changed", differences)
			}
			confirmEquipmentBytes(test, input, edited, item)
			test.Logf("%s slot %d level %d -> %d; item %08X; changed bytes %d", name, item.Slot, previous, item.Traits[0].Level, item.Hash, differences)
			return
		}
	}
	test.Fatal("no editable item")
}

func TestEquippedSigilCopy(test *testing.T) {
	testEquipmentCopy(test, false, false)
}

func TestEquippedStoneCopy(test *testing.T) {
	testEquipmentCopy(test, true, false)
}

func TestEquippedSigilReplacement(test *testing.T) {
	testEquipmentCopy(test, false, true)
}

func TestEquippedStoneReplacement(test *testing.T) {
	testEquipmentCopy(test, true, true)
}

func confirmEquipmentBytes(test *testing.T, input string, edited []byte, item EquippedItem) {
	test.Helper()
	save, err := LoadSave(input)
	if err != nil {
		test.Fatal(err)
	}
	slot := save.slotSpan()
	slotKind := GemSlotIDType
	if item.Weapon != 0 {
		slotKind = 2802
	}
	data, err := LoadSaveFile(input)
	if err != nil {
		test.Fatal(err)
	}
	var unit uint32
	for _, row := range data.SlotData.UIntTable {
		if row.IDType == slotKind && len(row.ValueData) == 1 && row.ValueData[0] == item.SlotID {
			unit = row.UnitID
			break
		}
	}
	write := func(field, kind, id, value uint32) {
		offsets, err := flatBufferUIntValueOffsets(slot, field, kind, id)
		if err != nil || len(offsets) != 1 {
			test.Fatal("missing field", kind, id)
		}
		binary.LittleEndian.PutUint32(slot[offsets[0]:], value)
	}
	base := 120000000 + (unit-30000)*100
	if item.Weapon != 0 {
		base = 130000000 + (unit-40000)*100
		write(7, 2816, unit, item.Hash)
	} else {
		write(7, 2703, unit, item.Hash)
		write(6, 2704, unit, uint32(item.Level))
	}
	for index, trait := range item.Traits {
		write(7, 1701, base+uint32(index), trait.Hash)
		write(6, 1702, base+uint32(index), uint32(trait.Level))
	}
	if err := save.FixChecksums(); err != nil || !bytes.Equal(edited, save.data) {
		test.Fatal("unexpected bytes outside the selected fields and checksum", err)
	}
}
