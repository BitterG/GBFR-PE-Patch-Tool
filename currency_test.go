package main

import (
	"encoding/binary"
	"errors"
	"math"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func encodeRIPMov64(rex, modrm byte, instrAddr, target uintptr) []byte {
	disp := int32(int64(target) - (int64(instrAddr) + 7))
	buf := []byte{rex, 0x8B, modrm, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(buf[3:7], uint32(disp))
	return buf
}

func TestCurrencyDecodeRIPRelativeMov64Target(t *testing.T) {
	tests := []struct {
		name      string
		instrAddr uintptr
		instr     []byte
		want      uintptr
		wantErr   bool
	}{
		{
			name:      "2.0.4 currencyRoot positive disp REX 0x48 ModRM 0x3D",
			instrAddr: 0x143F4ECC6,
			instr:     encodeRIPMov64(0x48, 0x3D, 0x143F4ECC6, 0x147D4E450),
			want:      0x147D4E450,
		},
		{
			name:      "2.0.4 cpStore positive disp REX 0x48 ModRM 0x05",
			instrAddr: 0x1421AAF89 + 8,
			instr:     encodeRIPMov64(0x48, 0x05, 0x1421AAF89+8, 0x147D29198),
			want:      0x147D29198,
		},
		{
			name:      "2.0.6 cpStore positive disp REX 0x48 ModRM 0x0D",
			instrAddr: 0x14422E22D + 8,
			instr:     encodeRIPMov64(0x48, 0x0D, 0x14422E22D+8, 0x147D29198),
			want:      0x147D29198,
		},
		{
			name:      "REX 0x4C r8-r15 positive disp ModRM 0x05",
			instrAddr: 0x1402D8C51,
			instr:     encodeRIPMov64(0x4C, 0x05, 0x1402D8C51, 0x147D4E450),
			want:      0x147D4E450,
		},
		{
			name:      "negative displacement REX 0x4C ModRM 0x3D",
			instrAddr: 0x147E00000,
			instr:     encodeRIPMov64(0x4C, 0x3D, 0x147E00000, 0x147D29198),
			want:      0x147D29198,
		},
		{
			name:      "reject non-RIP ModRM disp8 [rbp+0]",
			instrAddr: 0x140001000,
			instr:     []byte{0x48, 0x8B, 0x45, 0x00, 0x00, 0x00, 0x00},
			wantErr:   true,
		},
		{
			name:      "reject non-RIP ModRM SIB [rsp+disp32]",
			instrAddr: 0x140001000,
			instr:     []byte{0x48, 0x8B, 0x84, 0x24, 0x10, 0x00, 0x00},
			wantErr:   true,
		},
		{
			name:      "reject non-RIP ModRM [rcx+0x1B8]",
			instrAddr: 0x140001000,
			instr:     []byte{0x48, 0x8B, 0x89, 0xB8, 0x01, 0x00, 0x00},
			wantErr:   true,
		},
		{
			name:      "reject invalid REX prefix 0x49",
			instrAddr: 0x140001000,
			instr:     []byte{0x49, 0x8B, 0x05, 0x10, 0x00, 0x00, 0x00},
			wantErr:   true,
		},
		{
			name:      "reject non-MOV opcode 0x89",
			instrAddr: 0x140001000,
			instr:     []byte{0x48, 0x89, 0x05, 0x10, 0x00, 0x00, 0x00},
			wantErr:   true,
		},
		{
			name:      "reject short instruction",
			instrAddr: 0x140001000,
			instr:     []byte{0x48, 0x8B, 0x05, 0x10, 0x00, 0x00},
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeRIPRelativeMov64Target(tc.instrAddr, tc.instr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got target 0x%x", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got 0x%x, want 0x%x", got, tc.want)
			}
		})
	}
}

func TestCurrencyCandidatesMatching(t *testing.T) {
	for _, cand := range append(append([]ripMovCandidate{}, currencyRootCandidates...), cpStoreCandidates...) {
		if len(cand.Pattern) == 0 || len(cand.Pattern) != len(cand.Mask) {
			t.Fatalf("%s: invalid pattern/mask length %d/%d", cand.Name, len(cand.Pattern), len(cand.Mask))
		}
		if int(cand.MovOffset)+7 > len(cand.Pattern) {
			t.Fatalf("%s: MovOffset %d + 7 exceeds pattern len %d", cand.Name, cand.MovOffset, len(cand.Pattern))
		}
	}

	t.Run("currencyRootCandidates primary", func(t *testing.T) {
		cand := currencyRootCandidates[0]
		const matchAddr = uintptr(0x143FE3056)
		const target = uintptr(0x147D4E450)
		buf := append(encodeRIPMov64(0x48, 0x3D, matchAddr+cand.MovOffset, target),
			0x48, 0x8B, 0x89, 0xB8, 0x01, 0x00, 0x00,
			0x48, 0x85, 0xC9, 0x74, 0x2C,
		)
		if !matchPattern(buf, cand.Pattern, cand.Mask) {
			t.Fatal("primary currencyRootCandidate did not match")
		}
		got, err := decodeRIPRelativeMov64Target(matchAddr+cand.MovOffset, buf[cand.MovOffset:])
		if err != nil || got != target {
			t.Fatalf("decoded = (0x%x, %v), want (0x%x, nil)", got, err, target)
		}
	})

	t.Run("currencyRootCandidates fallback sub_1402D8C50/sub_1402D9D10", func(t *testing.T) {
		cand := currencyRootCandidates[1]
		for _, tc := range []struct {
			name      string
			matchAddr uintptr
			modrm     byte
		}{
			{"sub_1402D8C50", 0x1402D8C51, 0x05},
			{"sub_1402D9D10", 0x1402D9D11, 0x0D},
		} {
			const target = uintptr(0x147D4E450)
			buf := append(encodeRIPMov64(0x48, tc.modrm, tc.matchAddr+cand.MovOffset, target),
				0x8B, 0x40, 0x7C,
				0x4C, 0x8B, 0x40, 0x68,
				0x4C, 0x8B, 0x48, 0x40,
				0x48, 0x8B, 0x50, 0x50,
			)
			if !matchPattern(buf, cand.Pattern, cand.Mask) {
				t.Fatalf("%s: fallback currencyRootCandidate did not match", tc.name)
			}
			got, err := decodeRIPRelativeMov64Target(tc.matchAddr+cand.MovOffset, buf[cand.MovOffset:])
			if err != nil || got != target {
				t.Fatalf("%s: decoded = (0x%x, %v), want (0x%x, nil)", tc.name, got, err, target)
			}
		}
	})

	t.Run("cpStoreCandidates primary 2.0.4 and 2.0.6", func(t *testing.T) {
		cand := cpStoreCandidates[0]
		const target = uintptr(0x147D29198)
		for _, tc := range []struct {
			name      string
			matchAddr uintptr
			jneDisp   byte
			modrm     byte
		}{
			{"2.0.4", 0x1421AAF89, 0x21, 0x05},
			{"2.0.6", 0x14422E22D, 0x27, 0x0D},
		} {
			buf := append([]byte{0x81, 0xF9, 0xF8, 0x3B, 0x63, 0xCC, 0x75, tc.jneDisp},
				encodeRIPMov64(0x48, tc.modrm, tc.matchAddr+cand.MovOffset, target)...,
			)
			if !matchPattern(buf, cand.Pattern, cand.Mask) {
				t.Fatalf("%s: primary cpStoreCandidate did not match", tc.name)
			}
			got, err := decodeRIPRelativeMov64Target(tc.matchAddr+cand.MovOffset, buf[cand.MovOffset:])
			if err != nil || got != target {
				t.Fatalf("%s: decoded = (0x%x, %v), want (0x%x, nil)", tc.name, got, err, target)
			}
		}
	})

	t.Run("cpStoreCandidates fallback sub_14422EB70 and sub_14422F180", func(t *testing.T) {
		cand := cpStoreCandidates[1]
		const target = uintptr(0x147D29198)
		for _, tc := range []struct {
			name      string
			matchAddr uintptr
			modrm     byte
			tailModRM byte
		}{
			{"sub_14422EB70", 0x14422EC65, 0x05, 0x78},
			{"sub_14422F180", 0x14422F1C3, 0x0D, 0x79},
		} {
			buf := append([]byte{0x3D, 0xF8, 0x3B, 0x63, 0xCC, 0x0F, 0x85, 0x1A, 0x00, 0x00, 0x00},
				encodeRIPMov64(0x48, tc.modrm, tc.matchAddr+cand.MovOffset, target)...,
			)
			buf = append(buf, 0x83, tc.tailModRM, 0x04, 0x05)
			if !matchPattern(buf, cand.Pattern, cand.Mask) {
				t.Fatalf("%s: fallback cpStoreCandidate did not match", tc.name)
			}
			got, err := decodeRIPRelativeMov64Target(tc.matchAddr+cand.MovOffset, buf[cand.MovOffset:])
			if err != nil || got != target {
				t.Fatalf("%s: decoded = (0x%x, %v), want (0x%x, nil)", tc.name, got, err, target)
			}
		}
	})
}

func TestCurrencyResolveUniqueRIPStore(t *testing.T) {
	const moduleBase = uintptr(0x140000000)
	const moduleSize = uintptr(0x09000000)
	const storeA = uintptr(0x147D4E450)
	const storeB = uintptr(0x147D4E458)

	t.Run("two matches converging to same target succeed", func(t *testing.T) {
		m1 := uintptr(0x1402D8C51)
		m2 := uintptr(0x1402D9D11)
		instrs := map[uintptr][]byte{
			m1: encodeRIPMov64(0x48, 0x05, m1, storeA),
			m2: encodeRIPMov64(0x4C, 0x0D, m2, storeA),
		}
		got, err := resolveUniqueRIPStore([]uintptr{m1, m2}, 0, func(addr uintptr) ([]byte, error) {
			b, ok := instrs[addr]
			if !ok {
				return nil, errors.New("not found")
			}
			return b, nil
		}, moduleBase, moduleSize)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != storeA {
			t.Fatalf("got 0x%x, want 0x%x", got, storeA)
		}
	})

	t.Run("two matches with different targets error", func(t *testing.T) {
		m1 := uintptr(0x14422EC65)
		m2 := uintptr(0x14422F1C3)
		const offset = uintptr(11)
		instrs := map[uintptr][]byte{
			m1 + offset: encodeRIPMov64(0x48, 0x05, m1+offset, storeA),
			m2 + offset: encodeRIPMov64(0x48, 0x0D, m2+offset, storeB),
		}
		if _, err := resolveUniqueRIPStore([]uintptr{m1, m2}, offset, func(addr uintptr) ([]byte, error) {
			return instrs[addr], nil
		}, moduleBase, moduleSize); err == nil {
			t.Fatal("expected error for divergent targets, got nil")
		}
	})

	t.Run("out-of-module target rejected", func(t *testing.T) {
		for _, badTarget := range []uintptr{
			moduleBase - 8,
			moduleBase + moduleSize,
			moduleBase + moduleSize + 0x1000,
		} {
			m := uintptr(0x143FE3056)
			instr := encodeRIPMov64(0x48, 0x3D, m, badTarget)
			if _, err := resolveUniqueRIPStore([]uintptr{m}, 0, func(addr uintptr) ([]byte, error) {
				return instr, nil
			}, moduleBase, moduleSize); err == nil {
				t.Fatalf("expected error for out-of-module target 0x%x", badTarget)
			}
		}
	})
}

func TestCurrencyCharaDetachClearsStoreCaches(t *testing.T) {
	a := &App{
		currencyRootStoreAddr: 0x147D4E450,
		cpStoreAddr:           0x147D29198,
	}
	a.charaDetachLocked()
	if a.currencyRootStoreAddr != 0 {
		t.Fatalf("currencyRootStoreAddr = 0x%x, want 0", a.currencyRootStoreAddr)
	}
	if a.cpStoreAddr != 0 {
		t.Fatalf("cpStoreAddr = 0x%x, want 0", a.cpStoreAddr)
	}
}

func TestCurrencyGoldAndMSPWorkWithoutExtremeVoidCP(t *testing.T) {
	if _, err := (&App{}).CurrencyGetAll(); err == nil {
		t.Fatal("disconnected CurrencyGetAll() expected error, got nil")
	}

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

	image := make([]byte, 0x800)
	var pinned runtime.Pinner
	pinned.Pin(&image[0])
	defer pinned.Unpin()
	base := uintptr(unsafe.Pointer(&image[0]))

	copy(image, "MZ")
	binary.LittleEndian.PutUint32(image[0x3C:], peOffset)
	copy(image[peOffset:], "PE\x00\x00")
	binary.LittleEndian.PutUint32(image[peOffset+0x50:], uint32(len(image)))

	// currencyRootCandidates[0] pattern at rootRef
	copy(image[rootRef:], encodeRIPMov64(0x48, 0x3D, base+rootRef, base+rootSlot))
	copy(image[rootRef+7:], []byte{0x48, 0x8B, 0x89, 0xB8, 0x01, 0x00, 0x00, 0x48, 0x85, 0xC9, 0x74, 0x2C})
	binary.LittleEndian.PutUint64(image[rootSlot:], uint64(base+currencyRoot))

	// cpStoreCandidates[0] pattern at cpRef, leaving cpSlot null initially
	copy(image[cpRef:], []byte{0x81, 0xF9, 0xF8, 0x3B, 0x63, 0xCC, 0x75, 0x21})
	copy(image[cpRef+8:], encodeRIPMov64(0x48, 0x05, base+cpRef+8, base+cpSlot))

	binary.LittleEndian.PutUint32(image[currencyRoot+0x30:], 180)
	binary.LittleEndian.PutUint32(image[currencyRoot+0x98:], 11)
	binary.LittleEndian.PutUint32(image[currencyRoot+0x9C:], 5)

	app := &App{hProcess: windows.CurrentProcess(), moduleBase: base}
	items, err := app.CurrencyGetAll()
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]CurrencyInfo, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	for id, want := range map[string]int32{"rupies": 180, "msp": 11, "purple_msp": 5} {
		got := byID[id]
		if got.Error != "" || got.Value != want || got.RVA != rootSlot {
			t.Errorf("%s = %+v, want value %d and RVA 0x%x", id, got, want, rootSlot)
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
		if err != nil || got.ID != change.id || got.Value != int32(change.value) || got.RVA != rootSlot {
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

	// Once CP is initialized, the next refresh should make CP available too.
	binary.LittleEndian.PutUint64(image[cpSlot:], uint64(base+cpObject))
	binary.LittleEndian.PutUint32(image[cpValue:], 41)
	items, err = app.CurrencyGetAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == "cp_extreme_void" {
			if item.Error != "" || item.Value != 41 || item.RVA != cpSlot {
				t.Errorf("CP after loading its mode = %+v, want value 41 and RVA 0x%x", item, cpSlot)
			}
			return
		}
	}
	t.Error("CP row missing after loading its mode")
}
