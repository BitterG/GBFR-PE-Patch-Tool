package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestInventoryTargets(t *testing.T) {
	site, _ := hex.DecodeString("488b0d47cdb003448b86ac030000488dbe400300004889fae8e14e11fc")
	store, fn, err := inventoryTargets(inventoryCallerRVA, site, 0, 0x8000000)
	if err != nil || store != 0x7D4E910 || fn != 0x356AC0 {
		t.Fatalf("store=%x fn=%x err=%v", store, fn, err)
	}
	if _, _, err := inventoryTargets(inventoryCallerRVA, site, 0, 0x7000000); err == nil {
		t.Fatal("accepted out-of-module pointer")
	}
	site[24] = 0x90
	if _, _, err := inventoryTargets(inventoryCallerRVA, site, 0, 0x8000000); err == nil {
		t.Fatal("accepted missing call")
	}
}

// Optional read-only check against a local game image. No game launch required.
func TestInventoryGameImage(t *testing.T) {
	path := os.Getenv("GBFR_GAME_EXE")
	if path == "" {
		t.Skip("set GBFR_GAME_EXE to check the installed game")
	}
	f, err := pe.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	section := f.Section(".text")
	header, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if section == nil || !ok {
		t.Fatal("expected a 64-bit game with a .text section")
	}
	code, err := section.Data()
	if err != nil {
		t.Fatal(err)
	}
	start := uintptr(section.VirtualAddress)
	matches := findPatternMatches(code, start, inventoryCaller, inventoryCallerMask)
	if len(matches) != 1 {
		t.Fatalf("menu references: %x", matches)
	}
	store, fn, err := inventoryTargets(matches[0], code[matches[0]-start:], 0, uintptr(header.SizeOfImage))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("caller=%x store=%x enumerator=%x", matches[0], store, fn)
	if fn < start || fn-start >= uintptr(len(code)) || !matchesInventoryLayout(code[fn-start:]) {
		t.Fatal("inventory layout mismatch")
	}
	code[fn-start+0x7D] = 0xE9
	if matchesInventoryLayout(code[fn-start:]) {
		t.Fatal("accepted modified inventory reader")
	}
}

func inventoryTestBuffer(t *testing.T) (inventoryTable, []byte) {
	t.Helper()
	// Use real Windows reads and writes against a private buffer in this test process.
	data := make([]byte, inventoryEnd)
	var pinned runtime.Pinner
	pinned.Pin(&data[0])
	t.Cleanup(pinned.Unpin)
	root := uintptr(unsafe.Pointer(&data[0]))
	pinned.Pin(&root)
	table := inventoryTable{windows.CurrentProcess(), 123, uintptr(unsafe.Pointer(&root))}
	return table, data
}

func TestInventorySetOne(t *testing.T) {
	table, data := inventoryTestBuffer(t)
	put := func(off int, id, q uint32) {
		binary.LittleEndian.PutUint32(data[off:], id)
		binary.LittleEndian.PutUint32(data[off+4:], q)
	}
	put(inventoryStart, 0x81BF605C, 31)                // silver
	put(inventoryStart+inventoryStride, 0x04C18EEC, 5) // dangerous
	put(inventoryStart+2*inventoryStride, 0xDEADBEEF, 1)
	put(inventoryStart+3*inventoryStride, EmptyHash, 0)
	last := inventoryEnd - inventoryStride
	put(last, 0x5C07839A, 0) // gold with zero count
	items, err := table.read()
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%v err=%v", items, err)
	}
	gold := items[0]
	if gold.Hash != "5C07839A" {
		gold = items[1]
	}
	if gold.Hash != "5C07839A" || gold.Quantity != 0 {
		t.Fatal(gold)
	}
	expect := bytes.Clone(data)
	updated, err := table.set(gold.Hash, gold.Revision, 999)
	binary.LittleEndian.PutUint32(expect[last+4:], 999)
	if err != nil || updated.Quantity != 999 || !bytes.Equal(data, expect) {
		t.Fatalf("wrong quantity or unrelated bytes changed: %v", err)
	}
	reject := func(hash, rev string, qty int) {
		t.Helper()
		before := bytes.Clone(data)
		if _, err := table.set(hash, rev, qty); err == nil || !bytes.Equal(data, before) {
			t.Fatalf("unsafe edit %s %d", hash, qty)
		}
	}
	reject(gold.Hash, gold.Revision, 1)
	reject("81BF605C", updated.Revision, 1)
	reject(gold.Hash, updated.Revision, -1)
	reject(gold.Hash, updated.Revision, 1000)
	table.pid++
	reject(gold.Hash, updated.Revision, 1)
	table.pid--
	zero, err := table.set(gold.Hash, updated.Revision, 0)
	if err != nil || zero.Quantity != 0 {
		t.Fatal(err)
	}
	put(inventoryStart+4*inventoryStride, 0x5C07839A, 3)
	reject(gold.Hash, zero.Revision, 1)
	put(last, 0xDB1D4F35, 0)
	reject(gold.Hash, zero.Revision, 1)
}

func TestInventoryLargeStackReadOnly(t *testing.T) {
	table, data := inventoryTestBuffer(t)
	slot := data[inventoryStart:]
	binary.LittleEndian.PutUint32(slot, 0x09370A3A)
	binary.LittleEndian.PutUint32(slot[4:], 1000)
	binary.LittleEndian.PutUint32(slot[inventoryStride:], 0xDB1D4F35)
	binary.LittleEndian.PutUint32(slot[inventoryStride+4:], 0xFFFFFFFF)
	before := bytes.Clone(data)
	items, err := table.read()
	if err != nil || len(items) != 1 || !items[0].ReadOnly || items[0].Quantity != 1000 {
		t.Fatalf("expected a read-only voucher stack, got %v, %v", items, err)
	}
	if _, err := table.set(items[0].Hash, items[0].Revision, 999); err == nil || !bytes.Equal(before, data) {
		t.Fatal("large stack should be protected even if the caller requests a valid quantity")
	}
}

// A DLC backup supplies real IDs, unit indices and quantities. Only the test
// process's buffer is writable. The game and the save file are never written.
func TestInventoryDLCBackup(t *testing.T) {
	path := os.Getenv("GBFR_DLC_TEST_SAVE")
	if path == "" {
		t.Skip("set GBFR_DLC_TEST_SAVE to a DLC backup")
	}
	save, err := LoadSaveFile(path)
	if err != nil || save.SlotData == nil {
		t.Fatalf("cannot read slot: %v", err)
	}
	const slots = (inventoryEnd - inventoryStart) / inventoryStride
	ids := make(map[uint32]uint32)
	counts := make(map[uint32]int32)
	for _, u := range save.SlotData.UIntTable {
		if u.IDType == SaveID_ItemID && len(u.ValueData) == 1 {
			ids[u.UnitID] = u.ValueData[0]
		}
	}
	for _, u := range save.SlotData.IntTable {
		if u.IDType == SaveID_ItemCount && len(u.ValueData) == 1 {
			counts[u.UnitID] = u.ValueData[0]
		}
	}
	table, data := inventoryTestBuffer(t)
	offsets := make(map[string]int)
	for i := 0; i < slots; i++ {
		id, hasID := ids[uint32(i)]
		q, hasCount := counts[uint32(i)]
		if !hasID || !hasCount {
			t.Fatalf("missing ID or quantity for slot %d", i)
		}
		off := inventoryStart + i*inventoryStride
		binary.LittleEndian.PutUint32(data[off:], id)
		binary.LittleEndian.PutUint32(data[off+4:], uint32(q))
		offsets[fmt.Sprintf("%08X", id)] = off
	}
	items, err := table.read()
	if err != nil {
		t.Fatal(err)
	}
	// Check that the base item and late expansion entries actually reach the UI.
	want := map[string]string{
		"DB1D4F35": "圆石", "65063E17": "神代忆体", "DF713FA9": "超级存储器",
		"9FBA96D1": "漆黑小钳蟹", "58FC9B99": "高级炼成券", "1F4BAE8C": "终焉钢锭【暴击】",
	}
	readOnly := 0
	for _, item := range items {
		off, ok := offsets[item.Hash]
		if !ok || binary.LittleEndian.Uint32(data[off+4:]) != item.Quantity {
			t.Fatalf("incorrect item %s", item.Hash)
		}
		if name, check := want[item.Hash]; check {
			if item.NameCN != name {
				t.Fatalf("%s mapped to %s", item.Hash, item.NameCN)
			}
			t.Logf("%s slot=%d count=%d", name, (off-inventoryStart)/inventoryStride, item.Quantity)
			delete(want, item.Hash)
		}
		expected := bytes.Clone(data)
		if item.Quantity > inventoryWriteLimit {
			if !item.ReadOnly {
				t.Fatalf("large stack %s is editable", item.Hash)
			}
			if _, err := table.set(item.Hash, item.Revision, 0); err == nil || !bytes.Equal(data, expected) {
				t.Fatalf("large stack %s was not protected", item.Hash)
			}
			readOnly++
			continue
		}
		next := (item.Quantity + 1) % 1000
		binary.LittleEndian.PutUint32(expected[off+4:], next)
		got, err := table.set(item.Hash, item.Revision, int(next))
		if err != nil || got.Quantity != next || !bytes.Equal(data, expected) {
			t.Fatalf("single-item edit failed for %s: %v", item.Hash, err)
		}
	}
	if len(want) > 0 {
		t.Fatalf("required DLC fixture entries missing: %v", want)
	}
	t.Logf("verified individual edits for %d items and protected %d large stacks", len(items)-readOnly, readOnly)
}
