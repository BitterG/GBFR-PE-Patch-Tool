package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuestIDToNameUsesHexadecimalQuestIDs(t *testing.T) {
	for _, test := range []struct {
		questID uint32
		wantEN  string
		wantCN  string
	}{
		{questID: 0x401303, wantEN: "Worried about Papa", wantCN: "担心爸爸"},
		{questID: 0x401318, wantEN: "Worried about Papa", wantCN: "担心爸爸"},
	} {
		t.Run(test.wantEN, func(t *testing.T) {
			if got := questIDToName(test.questID); got != test.wantEN {
				t.Errorf("questIDToName(%#x) = %q, want %q", test.questID, got, test.wantEN)
			}
			if got := questIDToNameCN(test.questID); got != test.wantCN {
				t.Errorf("questIDToNameCN(%#x) = %q, want %q", test.questID, got, test.wantCN)
			}
		})
	}
}

func characterCountByName(stats []CharacterStat, name string) (CharacterStat, bool) {
	for _, stat := range stats {
		if stat.Name == name {
			return stat, true
		}
	}
	return CharacterStat{}, false
}

func TestCharacterStatsAutoDetectsByHashAcrossLayouts(t *testing.T) {
	// Pre-DLC converted layout: slot 9 = Ferry, slot 10 = Lancelot, slot 40 = Fraux.
	converted := &SaveDataBinary{UIntTable: []UIntSaveDataUnit{
		{IDType: SaveID_CharacterID, UnitID: 10009, ValueData: []uint32{0xC3FFD418}},
		{IDType: SaveID_CharacterQuestUse, UnitID: 10009, ValueData: []uint32{91}},
		{IDType: SaveID_CharacterID, UnitID: 10010, ValueData: []uint32{0x22E437E5}},
		{IDType: SaveID_CharacterQuestUse, UnitID: 10010, ValueData: []uint32{102}},
		{IDType: SaveID_CharacterID, UnitID: 10013, ValueData: []uint32{0x3E7C6413}}, // empty slot hash
		{IDType: SaveID_CharacterQuestUse, UnitID: 10013, ValueData: []uint32{77}},
		{IDType: SaveID_CharacterID, UnitID: 10040, ValueData: []uint32{0x646C3168}},
		{IDType: SaveID_CharacterQuestUse, UnitID: 10040, ValueData: []uint32{404}},
	}}

	convertedStats := characterStatsForSave(converted)
	if len(convertedStats) != 3 {
		t.Fatalf("converted stats count = %d, want 3: %+v", len(convertedStats), convertedStats)
	}
	if stat, ok := characterCountByName(convertedStats, "菲莉"); !ok || stat.Slot != 9 || stat.Count != 91 {
		t.Fatalf("converted 菲莉 = %+v, ok=%v; want slot 9 count 91", stat, ok)
	}
	if stat, ok := characterCountByName(convertedStats, "兰斯洛特"); !ok || stat.Slot != 10 || stat.Count != 102 {
		t.Fatalf("converted 兰斯洛特 = %+v, ok=%v; want slot 10 count 102", stat, ok)
	}
	if stat, ok := characterCountByName(convertedStats, "芙劳"); !ok || stat.Slot != 40 || stat.Count != 404 {
		t.Fatalf("converted 芙劳 = %+v, ok=%v; want slot 40 count 404", stat, ok)
	}

	// DLC new save layout: slot 2 = Fediel, slot 10 = Ferry, slot 34 = Fraux.
	dlc := &SaveDataBinary{UIntTable: []UIntSaveDataUnit{
		{IDType: SaveID_CharacterID, UnitID: 10002, ValueData: []uint32{0x74DD4C79}},
		{IDType: SaveID_CharacterQuestUse, UnitID: 10002, ValueData: []uint32{22}},
		{IDType: SaveID_CharacterID, UnitID: 10010, ValueData: []uint32{0xC3FFD418}},
		{IDType: SaveID_CharacterQuestUse, UnitID: 10010, ValueData: []uint32{108}},
		{IDType: SaveID_CharacterID, UnitID: 10034, ValueData: []uint32{0x646C3168}},
		{IDType: SaveID_CharacterQuestUse, UnitID: 10034, ValueData: []uint32{343}},
	}}

	dlcStats := characterStatsForSave(dlc)
	if len(dlcStats) != 3 {
		t.Fatalf("dlc stats count = %d, want 3: %+v", len(dlcStats), dlcStats)
	}
	if stat, ok := characterCountByName(dlcStats, "菲迪埃尔"); !ok || stat.Slot != 2 || stat.Count != 22 {
		t.Fatalf("dlc 菲迪埃尔 = %+v, ok=%v; want slot 2 count 22", stat, ok)
	}
	if stat, ok := characterCountByName(dlcStats, "菲莉"); !ok || stat.Slot != 10 || stat.Count != 108 {
		t.Fatalf("dlc 菲莉 = %+v, ok=%v; want slot 10 count 108", stat, ok)
	}
	if stat, ok := characterCountByName(dlcStats, "芙劳"); !ok || stat.Slot != 34 || stat.Count != 343 {
		t.Fatalf("dlc 芙劳 = %+v, ok=%v; want slot 34 count 343", stat, ok)
	}

	// Missing identity table returns empty instead of guessing positional slots.
	missingIDs := &SaveDataBinary{UIntTable: []UIntSaveDataUnit{
		{IDType: SaveID_CharacterQuestUse, UnitID: 10000, ValueData: []uint32{15}},
	}}
	if got := characterStatsForSave(missingIDs); len(got) != 0 {
		t.Fatalf("expected empty stats when identity hashes are absent, got %+v", got)
	}
}

func buildSyntheticCharacterSave(units []UIntSaveDataUnit) []byte {
	// Minimal FlatBuffers SaveDataBinary with only field 7 (UIntTable).
	var slot []byte
	appendU16 := func(v uint16) {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		slot = append(slot, b[:]...)
	}
	appendU32 := func(v uint32) {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		slot = append(slot, b[:]...)
	}
	appendI32 := func(v int32) {
		appendU32(uint32(v))
	}

	// Reserve root table offset at [0:4]
	appendU32(0)

	// Root vtable: vtableSize=20 (4 + 8*2), tableSize=8, fields 0..6 absent, field 7 at offset 4.
	rootVtablePos := len(slot)
	appendU16(20)
	appendU16(8)
	for i := 0; i < 7; i++ {
		appendU16(0)
	}
	appendU16(4)

	// Root table
	rootPos := len(slot)
	binary.LittleEndian.PutUint32(slot[0:4], uint32(rootPos))
	appendI32(int32(rootPos - rootVtablePos))
	uintVecFieldPos := len(slot)
	appendU32(0) // placeholder for UIntTable vector offset

	// Shared unit vtable: vtableSize=10 (4 + 3*2), tableSize=16, fields 0@4, 1@8, 2@12.
	unitVtablePos := len(slot)
	appendU16(10)
	appendU16(16)
	appendU16(4)
	appendU16(8)
	appendU16(12)
	appendU16(0) // align to 4

	// UIntTable vector header + table offsets
	vecPos := len(slot)
	binary.LittleEndian.PutUint32(slot[uintVecFieldPos:], uint32(vecPos-uintVecFieldPos))
	appendU32(uint32(len(units)))
	elemOffsetPositions := make([]int, len(units))
	for i := range units {
		elemOffsetPositions[i] = len(slot)
		appendU32(0)
	}

	// Write each unit table + its value vector
	for i, u := range units {
		tablePos := len(slot)
		binary.LittleEndian.PutUint32(slot[elemOffsetPositions[i]:], uint32(tablePos-elemOffsetPositions[i]))
		appendI32(int32(tablePos - unitVtablePos))
		appendU32(u.IDType)
		appendU32(u.UnitID)
		valVecFieldPos := len(slot)
		appendU32(0)

		valVecPos := len(slot)
		binary.LittleEndian.PutUint32(slot[valVecFieldPos:], uint32(valVecPos-valVecFieldPos))
		appendU32(uint32(len(u.ValueData)))
		for _, val := range u.ValueData {
			appendU32(val)
		}
	}

	// Pad so hashesOffset - SubSize >= StartOffset for every hashSectionInfo entry.
	for len(slot) < 0x180 {
		slot = append(slot, 0)
	}
	hashesOffset := len(slot)
	slot = append(slot, make([]byte, len(hashSectionInfos)*8)...)
	trailerStart := len(slot)
	slot = append(slot, make([]byte, 0x14)...)
	binary.LittleEndian.PutUint32(slot[trailerStart:], uint32(hashesOffset))
	if err := fixSlotDataHash(slot); err != nil {
		panic(err)
	}

	// Wrap in 52-byte outer SaveGameFile header.
	raw := make([]byte, 52+len(slot))
	binary.LittleEndian.PutUint64(raw[28:36], 52)
	binary.LittleEndian.PutUint64(raw[44:52], uint64(len(slot)))
	copy(raw[52:], slot)
	return raw
}

func TestUpdateCharacterStatValidatesHashAndUpdatesInPlace(t *testing.T) {
	dir := t.TempDir()
	savePath := filepath.Join(dir, "SaveData1.dat")
	raw := buildSyntheticCharacterSave([]UIntSaveDataUnit{
		{IDType: SaveID_HashSeed, UnitID: 0, ValueData: []uint32{0}},
		{IDType: SaveID_CharacterID, UnitID: 10010, ValueData: []uint32{0xC3FFD418}}, // 菲莉 at DLC slot 10
		{IDType: SaveID_CharacterQuestUse, UnitID: 10010, ValueData: []uint32{12}},
		{IDType: SaveID_CharacterID, UnitID: 10011, ValueData: []uint32{0x3E7C6413}}, // empty slot
		{IDType: SaveID_CharacterQuestUse, UnitID: 10011, ValueData: []uint32{0}},
	})
	if err := os.WriteFile(savePath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	app := &App{}
	stats, err := app.GetCharacterStats(savePath)
	if err != nil {
		t.Fatalf("GetCharacterStats failed: %v", err)
	}
	if len(stats) != 1 || stats[0].Slot != 10 || stats[0].Name != "菲莉" || stats[0].Count != 12 {
		t.Fatalf("unexpected initial stats: %+v", stats)
	}

	// Reject writing to an unrecognized/empty character slot.
	if err := app.UpdateCharacterStat(savePath, 11, 5); err == nil {
		t.Fatal("expected error when updating slot with unknown/empty character hash")
	}

	// Update valid slot 10 and verify reload + backup creation.
	if err := app.UpdateCharacterStat(savePath, 10, 99); err != nil {
		t.Fatalf("UpdateCharacterStat failed: %v", err)
	}

	reloaded, err := app.GetCharacterStats(savePath)
	if err != nil {
		t.Fatalf("GetCharacterStats after update failed: %v", err)
	}
	if len(reloaded) != 1 || reloaded[0].Count != 99 {
		t.Fatalf("unexpected reloaded stats: %+v", reloaded)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "SaveData1.dat.character.") && strings.HasSuffix(entry.Name(), ".bak") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatal("expected timestamped .bak backup file to be created")
	}
}
