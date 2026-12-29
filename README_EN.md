<p align="center">
  <img src="build/appicon.png" width="128" alt="GBFR Save Editor icon" />
</p>

# GBFR Save Editor

[简体中文](README.md)

A Windows desktop tool for **Granblue Fantasy: Relink**, providing save editing, sigil, summon, and wrightstone tools, loadout editing, runtime memory tweaks, in-game Auto Chat, and monster enhancements.

> The application uses English by default. On first launch, choose **English** or **Simplified Chinese** from the **Language** tab. Your choice is stored locally and restored on the next launch.

<img src="https://img.shields.io/github/downloads/BitterG/GBFR-PE-Patch-Tool/total" alt="GitHub downloads" />

The English README is translated from the Chinese README; refer to [README.md](README.md) if any wording differs.

## Feature Overview

The top navigation bar organizes features into collapsible groups (**Language**, **Gear & Equipment**, **Stats & Data**) and pinned tabs (**Monster Enhancement**, **Auto Chat**, **Miscellaneous**).

### Gear & Equipment (Saves & Live Memory)

- **Sigil Generator** — Search sigils; configure sigil level, primary/secondary traits, and trait levels. Supports queued batch writes and deletion of existing sigils.
- **Sigil Generator (New)** — Uses pure AOB scanning to read and edit the currently selected in-game sigil, its primary/secondary traits, and levels. Includes DLC / Endless Ragnarok data and legality validation.
- **Sigil Loadout Restore** — Restores character loadouts from exported or shared data.
- **Offline Loadout Editor** — Views and edits character equipment, sigils, masteries, and wrightstone setups without connecting to the game (supports importing player-loadout JSON from `villith/relink-logs`).
- **Wrightstone Generator** — Search wrightstones; configure three traits and their levels; batch-generate with a queue.
- **Wrightstone Generator (New)** — Uses pure AOB scanning to read and edit the currently selected weapon wrightstone in-game.
- **Summons** — Supports lightweight process attach (compatible with newer/incomplete saves) and AOB save mode; edit summon types (including new rarity-5 summons), main trait (capped at level 15), and tier 1–3 sub-params (tier-3 restricted to indices `0..2`).
- **Over Mastery** — AOB-based live memory scan, refresh, editing, and saving for all four Over Mastery slots.
- **In-place Editing** — Sigil and wrightstone save tools can overwrite the input save directly. Always back up your save first.

### Stats & Data

- **Character Statistics** — Connect to the running game to view and batch-edit character usage counts.
- **Inventory** — Back up your save first. In town in single-player mode, refresh inventory, search by English or Chinese name or ID, then set one existing entry to 0–999. Stacks above 999 are read-only. Reopen Inventory to see the result. Reloading may undo the change.
- **Quest Clears** — Scans save slots and displays quest clear counts and save summaries.
- **Unlock Titles** — View and unlock titles/badges in your save file.

### Monster Enhancement (Pinned Tab)

Injects the bundled `patch_core.dll` using AOB/RVA resolution when enabled, and restores original bytes from the Go side when disabled (requires Host or Solo play):

- **Monster HP Multiplier** — Scales effective monster HP and covers alternate/multi-boss branches.
- **Damage Taken Multiplier (Self)** — Scales incoming damage taken by your character in solo play.
- **Monster Stun Gauge Multiplier** — Scales monster stun gauge buildup.
- **Monster Overdrive State** — Set to **Empty**, **Full Yellow**, or **Auto OD** (automatically refills the yellow bar once after exiting OD).
- **OD Gauge Rate** — Scales OD gauge gain and drain rate across multiple inline/shared boss paths (including Beelzebub and dual bosses).

### Auto Chat (Pinned Tab)

Calls the game's own `sendMessage` / `Present` chain directly in-process via `patch_core.dll` (no keyboard simulation, AOB-resolved with fallback RVA):

- **Manual & Interval Sending** — Send immediately or on a repeating timer (minimum interval `3s`).
- **Grouped Hotkey Templates** — Configure text templates and global hotkeys (single key or key combination, active only when the game window is focused) organized by groups.
- **Rate Limit** — Shares a `1 message/sec` rate limit across manual, interval, hotkey, and HTTP API triggers.
- **External HTTP API** — Listens on `127.0.0.1:<port>` only (default port `17395`) for scripts, OBS, chat bridges, or automation tools:

```powershell
# PowerShell example (use curl.exe rather than the PowerShell curl alias)
curl.exe -X POST http://127.0.0.1:17395/api/chat/send -H "Content-Type: application/json" -d "{\"text\":\"hi\"}"
```

### Miscellaneous Tools (Pinned Tab)

Runtime features require the game to be running; some may require running the tool as administrator:

- **Currency Editor** — Multi-candidate AOB editor for **Rupies**, **MSP**, **Purple MSP**, and **CP (Extreme Void)**. Supports partial reads (if CP has not loaded yet, Rupies/MSP/Purple MSP remain editable while unavailable rows are marked as `Unavailable`), readback verification after writes, and empty-input protection.
- **No Material Consumption** — Replaces the removed Potion feature; blocks only negative material consumption while keeping normal item and potion gains intact (recommended to toggle off after use).
- **Player Position & Flight Mode** — AOB-based `X/Y/Z` coordinate read/write and world-axis flight (`W/A/S/D` + `Space`/`Ctrl` when the game window is focused).
- **Team Damage Meter** — Tracks actual monster HP loss (excluding overkill damage, scaled by the active Monster HP multiplier), with an optional desktop overlay window, font sizing, and reset.
- **Quest Result Countdown / Zero-Frame Chest Open** — AOB-based dual-float countdown editor (set to `0` for instant chest open).
- **Infinite Challenges (>10)** — AOB-based NOP patch removing the 10-quest consecutive challenge limit.
- **Wee Pincer Helpers** — Temporary inventory helper for normal/black Wee Pincers (auto-restores after 10 seconds) plus achievement helper.
- **100% Terminus Weapon Drop** — AOB-based patch removing the 80% exclusion roll on Proto Bahamut drops while keeping original unlock/ownership checks.
- **In-Game All Titles Unlock**, **Face Rune Visibility (Purple Skin Pack)** — Runtime toggles.
- **Update Check** — Check GitHub Releases for newer versions.

### Localization

- Switch the UI between **English** and **Simplified Chinese** on the fly.
- Sigil, trait, wrightstone, summon, and runtime-catalog names follow the active language, with regression tests guarding translation coverage.

## Before You Begin

1. Always back up your save before writing changes or using in-place editing.
2. Runtime memory edits and monster enhancements can affect other players in multiplayer. Inform teammates beforehand.
3. Most runtime tools use AOB pattern scanning for better resilience across game updates, though major patches may still require verification against release notes.

Default save location:

```text
C:\Users\YOUR_NAME\AppData\Local\GBFR\Saved\SaveGames\
```

## Quick Start

### Saves, Sigils, Wrightstones, and Summons

1. Open the relevant tab under **Gear & Equipment** or **Stats & Data** (e.g., **Sigil Generator**, **Wrightstone Generator**, **Summons**, or **Quest Clears**).
2. Choose a `.dat` save with **Browse** or pick an auto-detected save slot; live-memory tabs (**Sigil Generator (New)**, **Wrightstone Generator (New)**, **Summons**) require connecting to the running game.
3. Configure your edits, write to a new output file first to verify, and use **In-place Editing** only after confirming.

### Runtime Tools, Monster Enhancements, and Auto Chat

1. Start the game and load into a save.
2. Open **Monster Enhancement**, **Auto Chat**, **Miscellaneous**, **Over Mastery**, or **Character Statistics**.
3. Connect/refresh the game process and apply, write, or restore settings from the UI.
4. Most runtime patches reset when the game closes and must be reconnected and reapplied on the next session.

### Monster Enhancement Notes

- Entering `10` for **Monster HP Multiplier** produces the equivalent of `10× HP`.
- Entering `10` for **Damage Taken Multiplier (Self)** scales damage taken by `10×` in solo play.
- **OD Gauge Rate** — `10` scales OD gauge speed to `10×` (100 → 1000); `0.1` slows it to `1/10` (100 → 10); `1` disables scaling. Both gain and in-OD drain scale together.
- **Monster Overdrive State** supports **Empty**, **Full Yellow** (apply once), and **Auto OD** (refills the yellow bar once after exiting OD).
- Monster Enhancement and Auto Chat rely on the bundled `patch_core.dll` (extracted automatically at runtime).

## Building

### Requirements

- Windows amd64
- Go 1.23+
- [Bun](https://bun.sh/) (preferred when installed) or Node.js + npm
- [Wails CLI v2](https://wails.io/docs/gettingstarted/installation)
- Microsoft Edge WebView2 Runtime
- Visual Studio / MSBuild (called automatically by `build-windows.bat` via `build_dll.bat` to compile `src_dll/patch_core`)

Install Wails:

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

### One-Click Windows Build

Running `build-windows.bat` automatically builds `patch_core.dll`, generates Wails bindings, builds the frontend (`bun` or `npm`), and packages the desktop app:

```powershell
.\build-windows.bat
```

Build outputs:

```text
build\bin\GBFR PE Patch Tool.exe
build\bin\patch_core.dll
```

### Manual / Step-by-Step Build

```powershell
# Rebuild injection DLL only (Release x64)
.\build_dll.bat

# Install frontend dependencies
cd frontend
bun install   # or npm install
cd ..

# Development mode
wails dev

# Full build
wails build

# Build Go only (skip frontend compilation)
wails build -s -skipembedcreate
```

## Data and Project Structure

Main data files live in `data/` and are embedded in the binary:

| Path | Description |
| --- | --- |
| `data/sigils.json` | Sigil definitions |
| `data/traits.json` | Sigil trait definitions |
| `data/secondary-trait-rules.json` | Secondary-trait compatibility rules |
| `data/sigil-legality.json` | Sigil legality validation rules |
| `data/wrightstones.json` | Wrightstone definitions |
| `data/wrightstone_traits.json` | Wrightstone trait definitions |
| `data/summons.json` | Summon definitions |
| `data/summon_base_params.json` | Summon base parameters |
| `data/summon_skills.json` | Summon main-trait skill definitions |
| `data/summon_sub_params.json` | Summon tier 1–3 sub-param definitions |
| `data/badges.json` | Badge/title definitions |
| `data/quest_id.csv` / `data/quest_names_i18n.csv` | Quest ID and localized name mappings |
| `sigil_locale.go` / `wrightstone_locale.go` | Sigil, wrightstone, and runtime-catalog localization |

Key files and directories:

```text
.
├── main.go, app.go                 # Wails entry point, runtime memory tools, and patch controls
├── auto_chat.go, external_api.go   # Auto Chat logic, global hotkeys, and local HTTP API
├── flight.go                       # Flight mode and world-axis movement
├── damage_overlay_windows.go       # Desktop overlay for Team Damage Meter
├── sigil_*.go                      # Sigils, in-memory sigils, and loadout logic
├── wrightstone_*.go                # Wrightstones and weapon-wrightstone logic
├── save_*.go                       # Save scanning, parsing, and writes
├── overlimit.go                    # Over Mastery editor
├── summon_*.go                     # Summon editor
├── badge_store.go                  # Badge/title data reading and editing
├── internal/                       # Offline loadouts, JSON / relink-logs import/export, validation
├── frontend/src/components/        # Vue UI components
├── src_dll/patch_core/             # Monster Enhancement & Auto Chat injection DLL source
├── data/                           # Embedded JSON/CSV data
├── build_dll.bat                   # MSBuild script for patch_core.dll
└── build-windows.bat               # One-click Windows build script
```

## Disclaimer and Credits

This tool is provided for learning and research purposes only. You are solely responsible for any consequences of modifying game files, saves, or runtime memory.

- Sigil save parsing references [GBFR-Sigil-Generator](https://github.com/Xzire91x/GBFR-Sigil-Generator).
- Wrightstone addition parsing references [GBFR-Wrightstone-Generator](https://github.com/Xzire91x/GBFR-Wrightstone-Generator).
- Save parsing is based on [GBFRDataTools.SaveFile](https://github.com/Nenkai/GBFRDataTools/tree/master/GBFRDataTools.SaveFile).
- Character-loadout editing references [Whitelinker574/GBFR-PE-Patch-Tool](https://github.com/Whitelinker574/GBFR-PE-Patch-Tool).
