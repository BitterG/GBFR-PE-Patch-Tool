package main

import "testing"

func matchAOB(data, pattern []byte, mask []bool) bool {
	if len(data) < len(pattern) || len(pattern) != len(mask) {
		return false
	}
	for i := range pattern {
		if mask[i] && data[i] != pattern[i] {
			return false
		}
	}
	return true
}

func TestOverLimitSelectedPatternAndMasks(t *testing.T) {
	if len(overLimitSelectedPattern) != len(overLimitSelectedMask) {
		t.Fatalf("pattern len %d != mask len %d", len(overLimitSelectedPattern), len(overLimitSelectedMask))
	}

	hookedMask := overLimitSelectedHookedMask()
	if len(hookedMask) != len(overLimitSelectedPattern) {
		t.Fatalf("hooked mask len %d != pattern len %d", len(hookedMask), len(overLimitSelectedPattern))
	}
	for i := 0; i < len(overLimitSelectedOrig); i++ {
		if hookedMask[i] {
			t.Fatalf("hooked mask index %d should be wildcarded", i)
		}
	}

	// Live bytes at RVA 0x1C14AB4 (struct offset shifted to 0xA90)
	liveBytes := []byte{
		0x8B, 0x03, 0x89, 0x02, 0x8B, 0x43, 0x04, 0x89, 0x42, 0x04,
		0x48, 0x8B, 0x43, 0x08, 0x48, 0x89, 0x42, 0x08,
		0x49, 0x83, 0x86, 0x90, 0x0A, 0x00, 0x00, 0x10,
		0xEB, 0xCB, 0x48, 0x85, 0xF6,
	}
	// Legacy bytes (struct offset 0xAD8)
	legacyBytes := []byte{
		0x8B, 0x03, 0x89, 0x02, 0x8B, 0x43, 0x04, 0x89, 0x42, 0x04,
		0x48, 0x8B, 0x43, 0x08, 0x48, 0x89, 0x42, 0x08,
		0x49, 0x83, 0x86, 0xD8, 0x0A, 0x00, 0x00, 0x10,
		0xEB, 0xCB, 0x48, 0x85, 0xF6,
	}

	if !matchAOB(liveBytes, overLimitSelectedPattern, overLimitSelectedMask) {
		t.Fatal("overLimitSelectedPattern did not match live 0xA90 bytes")
	}
	if !matchAOB(legacyBytes, overLimitSelectedPattern, overLimitSelectedMask) {
		t.Fatal("overLimitSelectedPattern did not match legacy 0xAD8 bytes")
	}

	// Hooked state: first 7 bytes replaced with E9 <rel32> 90 90
	hookedLive := append([]byte{}, liveBytes...)
	copy(hookedLive[:7], []byte{0xE9, 0x12, 0x34, 0x56, 0x00, 0x90, 0x90})

	if matchAOB(hookedLive, overLimitSelectedPattern, overLimitSelectedMask) {
		t.Fatal("unhooked mask unexpectedly matched hooked bytes")
	}
	if !matchAOB(hookedLive, overLimitSelectedPattern, hookedMask) {
		t.Fatal("hooked mask did not match hooked live bytes")
	}

	// Negative case: wrong non-wildcard byte in tail must fail both masks
	corrupted := append([]byte{}, hookedLive...)
	corrupted[25] = 0x20 // expected 0x10 immediate
	if matchAOB(corrupted, overLimitSelectedPattern, hookedMask) {
		t.Fatal("hooked mask unexpectedly matched corrupted tail bytes")
	}
}
