package backend

import "testing"

func TestInfiniteChallengePatternDefinition(t *testing.T) {
	if len(infiniteChallengePattern) != 21 || len(infiniteChallengeMask) != 21 {
		t.Fatalf("unexpected pattern/mask length: pattern=%d mask=%d", len(infiniteChallengePattern), len(infiniteChallengeMask))
	}
	if len(infiniteChallengeOrig) != 2 || len(infiniteChallengePatch) != 2 {
		t.Fatalf("unexpected orig/patch length: orig=%d patch=%d", len(infiniteChallengeOrig), len(infiniteChallengePatch))
	}
	for i, masked := range infiniteChallengeMask {
		wantMasked := !((i >= 11 && i < 15) || (i >= 17 && i < 21))
		if masked != wantMasked {
			t.Fatalf("mask[%d] = %v, want %v", i, masked, wantMasked)
		}
	}
}

func TestInfiniteChallengeFindPatternMatches(t *testing.T) {
	const base = uintptr(0x143173C9F)

	// ControllerResultReward::slot[28] (sub_143173AE0):
	//   +0x00: 8B 97 E0 05 00 00       mov edx, [rdi+5E0h]
	//   +0x06: FF C2                   inc edx  <-- patch target
	//   +0x08: 31 C9                   xor ecx, ecx
	//   +0x0A: 84 C0                   test al, al
	//   +0x0C: 0F 44 D1                cmovz edx, ecx
	//   +0x0F: 88 87 DC 05 00 00       mov [rdi+5DCh], al
	//   +0x15: 89 97 E0 05 00 00       mov [rdi+5E0h], edx
	// Followed by nearby +5E4h inc edx block (must NOT match):
	//   8B 97 E4 05 00 00 FF C2 84 C0 0F 45 CA 89 8F E4 05 00 00
	realBytes := []byte{
		0x8B, 0x97, 0xE0, 0x05, 0x00, 0x00,
		0xFF, 0xC2,
		0x31, 0xC9,
		0x84, 0xC0,
		0x0F, 0x44, 0xD1,
		0x88, 0x87, 0xDC, 0x05, 0x00, 0x00,
		0x89, 0x97, 0xE0, 0x05, 0x00, 0x00,
		0x90, 0x90, 0x90, 0x90,
		0x8B, 0x97, 0xE4, 0x05, 0x00, 0x00,
		0xFF, 0xC2,
		0x84, 0xC0,
		0x0F, 0x45, 0xCA,
		0x89, 0x8F, 0xE4, 0x05, 0x00, 0x00,
	}

	patchedPattern := append([]byte(nil), infiniteChallengePattern...)
	copy(patchedPattern, infiniteChallengePatch)

	matches := findPatternMatches(realBytes, base, infiniteChallengePattern, infiniteChallengeMask)
	if len(matches) != 1 || matches[0] != base+6 {
		t.Fatalf("unpatched matches = %v, want [%#x]", matches, base+6)
	}

	patchedBytes := append([]byte(nil), realBytes...)
	copy(patchedBytes[6:8], infiniteChallengePatch)

	if unpatchedOnPatched := findPatternMatches(patchedBytes, base, infiniteChallengePattern, infiniteChallengeMask); len(unpatchedOnPatched) != 0 {
		t.Fatalf("unpatched pattern unexpectedly matched patched bytes (including nearby +5E4h block): %v", unpatchedOnPatched)
	}

	patchedMatches := findPatternMatches(patchedBytes, base, patchedPattern, infiniteChallengeMask)
	if len(patchedMatches) != 1 || patchedMatches[0] != base+6 {
		t.Fatalf("patched matches = %v, want [%#x]", patchedMatches, base+6)
	}

	// Verify displaced struct offsets (DC 05 -> E4 05, E0 05 -> E8 05) still match uniquely.
	displaced := append([]byte(nil), realBytes...)
	displaced[17], displaced[18] = 0xE4, 0x05
	displaced[23], displaced[24] = 0xE8, 0x05
	displacedMatches := findPatternMatches(displaced, base, infiniteChallengePattern, infiniteChallengeMask)
	if len(displacedMatches) != 1 || displacedMatches[0] != base+6 {
		t.Fatalf("displaced unpatched matches = %v, want [%#x]", displacedMatches, base+6)
	}

	displacedPatched := append([]byte(nil), displaced...)
	copy(displacedPatched[6:8], infiniteChallengePatch)
	displacedPatchedMatches := findPatternMatches(displacedPatched, base, patchedPattern, infiniteChallengeMask)
	if len(displacedPatchedMatches) != 1 || displacedPatchedMatches[0] != base+6 {
		t.Fatalf("displaced patched matches = %v, want [%#x]", displacedPatchedMatches, base+6)
	}

	// Verify standalone nearby +5E4h inc edx block never matches either pattern.
	nearbyBlock := []byte{
		0x8B, 0x97, 0xE4, 0x05, 0x00, 0x00,
		0xFF, 0xC2,
		0x84, 0xC0,
		0x0F, 0x45, 0xCA,
		0x89, 0x8F, 0xE4, 0x05, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	if m := findPatternMatches(nearbyBlock, base, infiniteChallengePattern, infiniteChallengeMask); len(m) != 0 {
		t.Fatalf("nearby +5E4h block unexpectedly matched unpatched pattern: %v", m)
	}
	nearbyPatched := append([]byte(nil), nearbyBlock...)
	copy(nearbyPatched[6:8], infiniteChallengePatch)
	if m := findPatternMatches(nearbyPatched, base, patchedPattern, infiniteChallengeMask); len(m) != 0 {
		t.Fatalf("nearby +5E4h block unexpectedly matched patched pattern: %v", m)
	}
}
