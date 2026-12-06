package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedPayloadsMatchDiskByteForByte(t *testing.T) {
	byteChecks := []struct {
		name string
		got  []byte
		path string
	}{
		{"patchCoreDLL", patchCoreDLL, "build/bin/patch_core.dll"},
		{"badgeNamesRaw", badgeNamesRaw, "data/badges.json"},
		{"questCSVData", questCSVData, "internal/backend/data/quest_names_i18n.csv"},
		{"summonTypesJSON", summonTypesJSON, "data/summons.json"},
		{"summonSkillsJSON", summonSkillsJSON, "data/summon_skills.json"},
		{"summonSubParamsJSON", summonSubParamsJSON, "data/summon_sub_params.json"},
	}
	for _, tc := range byteChecks {
		want, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("read disk %s: %v", tc.path, err)
		}
		if !bytes.Equal(tc.got, want) {
			t.Fatalf("%s mismatch vs %s (got %d bytes, want %d bytes)", tc.name, tc.path, len(tc.got), len(want))
		}
	}

	fsChecks := []struct {
		fsys  fs.ReadFileFS
		paths []string
	}{
		{
			fsys: dataFiles,
			paths: []string{
				"data/sigils.json",
				"data/traits.json",
				"data/secondary-trait-rules.json",
				"data/sigil-legality.json",
			},
		},
		{
			fsys: wrightstoneDataFiles,
			paths: []string{
				"data/wrightstones.json",
				"data/wrightstone_traits.json",
			},
		},
	}
	for _, group := range fsChecks {
		for _, p := range group.paths {
			want, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read disk %s: %v", p, err)
			}
			got, err := group.fsys.ReadFile(p)
			if err != nil {
				t.Fatalf("embed ReadFile(%s): %v", p, err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("embed %s mismatch (got %d bytes, want %d bytes)", p, len(got), len(want))
			}
		}
	}

	// Verify frontend/dist embedded FS matches disk byte-for-byte, including Stat uncompressed size.
	distCount := 0
	err := filepath.WalkDir("frontend/dist", func(diskPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		embedPath := filepath.ToSlash(diskPath)
		want, err := os.ReadFile(diskPath)
		if err != nil {
			return err
		}
		got, err := fs.ReadFile(assets, embedPath)
		if err != nil {
			t.Fatalf("assets ReadFile(%s): %v", embedPath, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("assets %s mismatch (got %d bytes, want %d bytes)", embedPath, len(got), len(want))
		}
		info, err := fs.Stat(assets, embedPath)
		if err != nil {
			t.Fatalf("assets Stat(%s): %v", embedPath, err)
		}
		if info.Size() != int64(len(want)) {
			t.Fatalf("assets Stat(%s).Size = %d, want %d", embedPath, info.Size(), len(want))
		}
		distCount++
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend/dist: %v", err)
	}
	if distCount == 0 {
		t.Fatalf("expected at least 1 file in frontend/dist")
	}
}
