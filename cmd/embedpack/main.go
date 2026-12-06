// Command embedpack compresses embedded production payloads into gitignored
// embed_gz/ directories for `-tags compress_embeds` builds.
package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type packSpec struct {
	src string
	dst string
	// alwaysGzip forces writing a .gz file (used for []byte embeds).
	// When false (used for fs.FS trees), only writes .gz when compressed is smaller.
	alwaysGzip bool
}

var rootFiles = []packSpec{
	{src: "build/bin/patch_core.dll", dst: "embed_gz/build/bin/patch_core.dll.gz", alwaysGzip: true},
	{src: "data/badges.json", dst: "embed_gz/data/badges.json.gz", alwaysGzip: true},
	{src: "data/sigils.json", dst: "embed_gz/data/sigils.json.gz", alwaysGzip: true},
	{src: "data/traits.json", dst: "embed_gz/data/traits.json.gz", alwaysGzip: true},
	{src: "data/secondary-trait-rules.json", dst: "embed_gz/data/secondary-trait-rules.json.gz", alwaysGzip: true},
	{src: "data/sigil-legality.json", dst: "embed_gz/data/sigil-legality.json.gz", alwaysGzip: true},
	{src: "data/summons.json", dst: "embed_gz/data/summons.json.gz", alwaysGzip: true},
	{src: "data/summon_skills.json", dst: "embed_gz/data/summon_skills.json.gz", alwaysGzip: true},
	{src: "data/summon_sub_params.json", dst: "embed_gz/data/summon_sub_params.json.gz", alwaysGzip: true},
	{src: "data/wrightstones.json", dst: "embed_gz/data/wrightstones.json.gz", alwaysGzip: true},
	{src: "data/wrightstone_traits.json", dst: "embed_gz/data/wrightstone_traits.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/quest_names_i18n.csv", dst: "embed_gz/internal/backend/data/quest_names_i18n.csv.gz", alwaysGzip: true},
}

var backendFiles = []packSpec{
	{src: "internal/backend/resources/patch_core.dll", dst: "internal/backend/embed_gz/resources/patch_core.dll.gz", alwaysGzip: true},
	{src: "internal/backend/data/badges.json", dst: "internal/backend/embed_gz/data/badges.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/ap_tree_panel_growth.json", dst: "internal/backend/embed_gz/data/ap_tree_panel_growth.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/logs_skillboard_layout.json", dst: "internal/backend/embed_gz/data/logs_skillboard_layout.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/logs_skillboard_zh_cn.json", dst: "internal/backend/embed_gz/data/logs_skillboard_zh_cn.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/trait_values.json", dst: "internal/backend/embed_gz/data/trait_values.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/trait_values_202.json", dst: "internal/backend/embed_gz/data/trait_values_202.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/summon_main_trait_values_202.json", dst: "internal/backend/embed_gz/data/summon_main_trait_values_202.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/weapon_stats.json", dst: "internal/backend/embed_gz/data/weapon_stats.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/skillboard_nodes.json", dst: "internal/backend/embed_gz/data/skillboard_nodes.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/skill_names.json", dst: "internal/backend/embed_gz/data/skill_names.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/items.json", dst: "internal/backend/embed_gz/data/items.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/weapons.json", dst: "internal/backend/embed_gz/data/weapons.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/runtime_patch_catalog.json", dst: "internal/backend/embed_gz/data/runtime_patch_catalog.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/runtime_patch_overrides_2.0.2.json", dst: "internal/backend/embed_gz/data/runtime_patch_overrides_2.0.2.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/quest_names_i18n.csv", dst: "internal/backend/embed_gz/data/quest_names_i18n.csv.gz", alwaysGzip: true},
	{src: "internal/backend/data/sigils.json", dst: "internal/backend/embed_gz/data/sigils.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/traits.json", dst: "internal/backend/embed_gz/data/traits.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/secondary-trait-rules.json", dst: "internal/backend/embed_gz/data/secondary-trait-rules.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/summons.json", dst: "internal/backend/embed_gz/data/summons.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/summon_skills.json", dst: "internal/backend/embed_gz/data/summon_skills.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/summon_sub_params.json", dst: "internal/backend/embed_gz/data/summon_sub_params.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/summon_natural_rules_202.json", dst: "internal/backend/embed_gz/data/summon_natural_rules_202.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/wrightstones.json", dst: "internal/backend/embed_gz/data/wrightstones.json.gz", alwaysGzip: true},
	{src: "internal/backend/data/wrightstone_traits.json", dst: "internal/backend/embed_gz/data/wrightstone_traits.json.gz", alwaysGzip: true},
}

func compressBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	w.Header.ModTime = time.Time{}
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writePacked(spec packSpec) (int64, int64, error) {
	raw, err := os.ReadFile(spec.src)
	if err != nil {
		return 0, 0, fmt.Errorf("read %s: %w", spec.src, err)
	}
	gz, err := compressBytes(raw)
	if err != nil {
		return 0, 0, fmt.Errorf("compress %s: %w", spec.src, err)
	}
	dst := spec.dst
	out := gz
	if !spec.alwaysGzip && len(gz) >= len(raw) {
		out = raw
	} else if !spec.alwaysGzip {
		dst = spec.dst + ".gz"
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, 0, err
	}
	if err := os.WriteFile(dst, out, 0o644); err != nil {
		return 0, 0, fmt.Errorf("write %s: %w", dst, err)
	}
	return int64(len(raw)), int64(len(out)), nil
}

func main() {
	for _, dir := range []string{"embed_gz", "internal/backend/embed_gz"} {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(os.Stderr, "[embedpack] clean %s: %v\n", dir, err)
			os.Exit(1)
		}
	}

	var totalRaw, totalPacked int64
	specs := append([]packSpec{}, rootFiles...)
	specs = append(specs, backendFiles...)

	for _, spec := range specs {
		raw, packed, err := writePacked(spec)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[embedpack] %v\n", err)
			os.Exit(1)
		}
		totalRaw += raw
		totalPacked += packed
	}

	distRoot := "frontend/dist"
	var distCount int
	err := filepath.WalkDir(distRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(distRoot, path)
		if err != nil {
			return err
		}
		dst := filepath.Join("embed_gz", "frontend", "dist", rel)
		raw, packed, err := writePacked(packSpec{src: path, dst: dst, alwaysGzip: false})
		if err != nil {
			return err
		}
		totalRaw += raw
		totalPacked += packed
		distCount++
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "[embedpack] walk %s: %v\n", distRoot, err)
		os.Exit(1)
	}
	if distCount == 0 {
		fmt.Fprintf(os.Stderr, "[embedpack] %s has no files; build frontend first\n", distRoot)
		os.Exit(1)
	}

	fmt.Printf("[embedpack] OK: %d files packed, %.2f MiB -> %.2f MiB (saved %.2f MiB)\n",
		len(specs)+distCount,
		float64(totalRaw)/(1024*1024),
		float64(totalPacked)/(1024*1024),
		float64(totalRaw-totalPacked)/(1024*1024),
	)
}
