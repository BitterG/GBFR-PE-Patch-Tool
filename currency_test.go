package main

import (
	"encoding/binary"
	"math"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCurrencyGoldAndMSPWorkWithoutExtremeVoidCP(t *testing.T) {
	const (
		peOffset     = 0x80
		rootRef      = 0x200
		cpRef        = 0x240
		rootSlot     = 0x380
		cpSlot       = 0x388
		currencyRoot = 0x500
		cpObject     = 0x680
		cpValue      = cpObject + 0x24
	)
	// Model the module in this test process. The CP pointer stays null,
	// as it would before its game mode has been loaded.
	image := make([]byte, 0x800)
	var pinned runtime.Pinner
	pinned.Pin(&image[0])
	defer pinned.Unpin()
	base := uintptr(unsafe.Pointer(&image[0]))
	copy(image, "MZ")
	binary.LittleEndian.PutUint32(image[0x3C:], peOffset)
	copy(image[peOffset:], "PE\x00\x00")
	binary.LittleEndian.PutUint32(image[peOffset+0x50:], uint32(len(image)))
	copy(image[rootRef:], currencyRootPattern)
	binary.LittleEndian.PutUint32(image[rootRef+3:], rootSlot-(rootRef+7))
	binary.LittleEndian.PutUint64(image[rootSlot:], uint64(base+currencyRoot))
	copy(image[cpRef:], cpStorePattern)
	binary.LittleEndian.PutUint32(image[cpRef+11:], cpSlot-(cpRef+15))
	binary.LittleEndian.PutUint32(image[currencyRoot+0x30:], 180)
	binary.LittleEndian.PutUint32(image[currencyRoot+0x98:], 11)

	app := &App{hProcess: windows.CurrentProcess(), moduleBase: base}
	items, err := app.CurrencyGetAll()
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]CurrencyInfo, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	for id, want := range map[string]int32{"rupies": 180, "msp": 11} {
		if got := byID[id]; got.Error != "" || got.Value != want {
			t.Errorf("%s = %+v, want %d", id, got, want)
		}
	}
	if byID["cp_extreme_void"].Error == "" {
		t.Error("CP should be unavailable with a null pointer")
	}

	for _, change := range []struct {
		id    string
		value int
	}{
		{id: "rupies", value: 240},
		{id: "msp", value: 32},
		{id: "msp", value: 0},
	} {
		got, err := app.CurrencySetOne(change.id, change.value)
		if err != nil || got.ID != change.id || got.Value != int32(change.value) {
			t.Errorf("CurrencySetOne(%q, %d) = %+v, %v", change.id, change.value, got, err)
		}
	}
	if got := binary.LittleEndian.Uint32(image[currencyRoot+0x30:]); got != 240 {
		t.Errorf("gold in memory = %d, want 240", got)
	}
	if got := binary.LittleEndian.Uint32(image[currencyRoot+0x98:]); got != 0 {
		t.Errorf("MSP in memory = %d, want 0", got)
	}

	if _, err := app.CurrencySetOne("rupies", -1); err == nil {
		t.Error("negative gold must be rejected")
	}
	tooLarge := int64(math.MaxInt32) + 1
	if int64(int(tooLarge)) == tooLarge {
		if _, err := app.CurrencySetOne("rupies", int(tooLarge)); err == nil {
			t.Error("gold above the signed 32-bit range must be rejected")
		}
	}
	if got := binary.LittleEndian.Uint32(image[currencyRoot+0x30:]); got != 240 {
		t.Errorf("rejected inputs changed gold in memory to %d", got)
	}

	// Once the mode loads, the next refresh should make CP available too.
	binary.LittleEndian.PutUint64(image[cpSlot:], uint64(base+cpObject))
	binary.LittleEndian.PutUint32(image[cpValue:], 41)
	items, err = app.CurrencyGetAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == "cp_extreme_void" {
			if item.Error != "" || item.Value != 41 {
				t.Errorf("CP after loading its mode = %+v, want 41", item)
			}
			return
		}
	}
	t.Error("CP row missing after loading its mode")
}
