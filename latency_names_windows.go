//go:build windows

package main

// 玩家名称解析：
//
// 1. 主路径（确定性内存直读，< 0.1ms，无堆扫描）：
//    对游戏进程 granblue_fantasy_relink.exe 的 .text 段做一次 AOB 定位（按 PID 缓存），
//    每次轮询通过十余次小规模 ReadProcessMemory 直接读取：
//      - hw::network::LobbyPlayFab 成员向量：精确给出每个玩家的
//        EntityID ↔ 槽位(0..3) ↔ 入房序号 ↔ 平台 ↔ 平台账号ID ↔ 平台昵称 ↔ is_local/is_owner；
//      - SaveRoot 的在线/活跃 4 槽 CharaData 表（+0xDC0 优先，+0xD40 兜底）：
//        按精确大厅槽位 (0..3) 给出每个玩家的游戏内昵称，并过滤 AI 队友（record_mode==5 / is_online==0）；
//      - LocalProfile (+0x434)：实时给出本机玩家的游戏内昵称（大厅/任务/单人均可立即拿到）；
//      - SBA_SLOT_HANDLES（可选任务内兜底）：在任务内 SaveRoot 尚未同步时按实体表补齐游戏内昵称。
//
// 2. 兜底路径（锚点 + 投票堆扫描）：
//    仅当未来游戏更新导致 AOB 失效、且仍有端点缺少平台昵称时才启用。
//    采用按 EntityID 粒度的持久化缓存（不再因同房人数变化清空所有已知名字，
//    也不再用空扫描结果覆盖已识别的名字）。

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	latencyNameWinBack         = 0x180 // 锚点往前回看的字节数
	latencyNameWinFwd          = 0x20  // 锚点往后多读一点，避免正好卡在块边界
	latencyNameChunk           = 4 << 20
	latencyNameMaxAnchors      = 48     // 每个 entityID 最多参考多少个「干净」锚点
	latencyNameMaxCleanChecks  = 200000 // 单次扫描最多做多少次干净候选判定
	latencyNameMaxTotalChecks  = 600000 // 包含噪声窗口在内的总判定上限，防止单次扫描卡死
	latencyNameCacheTTL        = 5 * time.Minute
	latencyNameMissRetryDelay  = 4 * time.Second
	latencyNameMinVotes        = 2
	latencyNameEarlyStop       = 4 // 每个 entityID 攒够这么多个干净锚点就可以提前收工
	latencyMemResolveRetryWait = 5 * time.Second
	latencyCharaSentinelID     = uint32(0x887AE0B0)
	latencyMaxUserPtr          = uint64(0x00007FFFFFFFFFFF)
	latencyMinUserPtr          = uint64(0x0000000000010000)
)

// AOB 特征码（均在 granblue_fantasy_relink.exe .text 段唯一命中）。
const (
	aobLobbyMgrPtr        = "8B 41 04 BE FF FF FF FF 83 F8 03 0F 85 ?? ?? ?? ?? 48 89 CF 48 8B 81 80 04 00 00 48 85 C0 74 ?? 80 38 00 74 ?? 48 8B 05 ?? ?? ?? ?? 48 8B 40 18 48 85 C0 74 ?? 48 8B 48 68 48 8B 01 FF 90 10 01 00 00"
	aobLobbyOwnerSlotFn   = "48 8B 91 ?? ?? 00 00 48 8B 89 ?? ?? 00 00 B8 FF FF FF FF 48 39 CA 74 17 0F 1F 84 00 00 00 00 00 80 7A 02 00 75 0A 48 83 C2 ?? 48 39 CA 75 F1 C3 8B 42 ?? C3"
	aobSaveRootPtr        = "48 8B 0D ?? ?? ?? ?? 48 8D 54 24 64 E8 ?? ?? ?? ?? 48 8B 0D ?? ?? ?? ?? 8B 94 24 18 03 00 00 E8"
	aobSaveRootTables     = "49 8D B5 ?? ?? 00 00 49 83 BD ?? ?? 00 00 00 75 25 49 83 BD ?? ?? 00 00 00 75 1B 49 83 BD ?? ?? 00 00 00 75 11 49 83 BD ?? ?? 00 00 00 75 07 49 8D B5 ?? ?? 00 00"
	aobDeserializeProfile = "48 89 D6 48 89 CF 48 8D 91 DA 02 00 00 48 8D 8E ?? ?? 00 00 E8 ?? ?? ?? ?? 8B 87 B4 02 00 00 89 86 ?? ?? 00 00 8B 87 B8 02 00 00 89 86 ?? ?? 00 00"
	aobLocalProfilePtr    = "48 8B 0D ?? ?? ?? ?? 48 8D 55 D8 41 B8 F8 2F 27 13 E8"
	aobLocalNameCase      = "41 81 F8 F8 2F 27 13 0F 84 ?? ?? ?? ?? 41 81 F8 20 E9 68 15 0F 85 ?? ?? ?? ?? 31 C0 80 7E"
	aobSBASlotHandles     = "C7 44 24 24 FF FF FF FF 8B 05 ?? ?? ?? ?? 85 C0 74 ?? 48 8B 15 ?? ?? ?? ?? 4C 8B 05 ?? ?? ?? ?? 48 8B 0D ?? ?? ?? ?? FF C8"
)

// latencyMemLobbyMember 是从游戏内存 LobbyPlayFab 向量读出的一名房间成员。
type latencyMemLobbyMember struct {
	EntityID        string
	Slot            int
	JoinSeq         int
	Platform        string
	PlatformAccount string
	PlatformName    string
	IsLocal         bool
	IsOwner         bool
}

// latencyMemorySnapshot 是单次确定性内存直读的结果。
type latencyMemorySnapshot struct {
	PID             uint32
	LobbyMembers    []latencyMemLobbyMember
	SlotInGameNames map[int]string
	LocalInGameName string
	Err             string
}

type latencyMemOffsets struct {
	hasLobby          bool
	lobbyMgrPtrRVA    uint32
	lobbyVecBegin     uint32
	lobbyVecEnd       uint32
	lobbyMemberStride uint32
	lobbySlotOff      uint32

	hasSaveRoot    bool
	saveRootRVA    uint32
	onlineTableOff uint32
	activeTableOff uint32
	charaNameOff   uint32
	charaSlotOff   uint32
	charaIDOff     uint32

	hasLocalProfile    bool
	localProfilePtrRVA uint32
	localNameOff       uint32

	hasSBA            bool
	sbaSlotHandlesRVA uint32
	entityTableRVA    uint32
}

type latencyMemReader struct {
	mu                 sync.Mutex
	pid                uint32
	modBase            uintptr
	offsets            latencyMemOffsets
	offsetsResolved    bool
	lastResolveAttempt time.Time
}

var latencyMem latencyMemReader

// ── AOB 与二进制解析纯函数（供单元测试直接覆盖）──────────────────────────────

func parseLatencyAOB(sig string) ([]byte, []byte) {
	fields := strings.Fields(sig)
	pattern := make([]byte, len(fields))
	mask := make([]byte, len(fields))
	for i, token := range fields {
		if token == "?" || token == "??" {
			mask[i] = 0x00
			continue
		}
		v, err := strconv.ParseUint(token, 16, 8)
		if err != nil {
			mask[i] = 0x00
			continue
		}
		pattern[i] = byte(v)
		mask[i] = 0xFF
	}
	return pattern, mask
}

// findLatencyAOBUnique 在 data 中查找 pattern/mask，仅当唯一命中时返回偏移与 true。
func findLatencyAOBUnique(data, pattern, mask []byte) (int, bool) {
	pLen := len(pattern)
	if pLen == 0 || len(mask) != pLen || len(data) < pLen {
		return -1, false
	}
	// 选第一个非通配符字节做快速预筛。
	anchorIdx := -1
	for i := 0; i < pLen; i++ {
		if mask[i] == 0xFF {
			anchorIdx = i
			break
		}
	}
	if anchorIdx < 0 {
		return -1, false
	}
	anchorByte := pattern[anchorIdx]
	found := -1
	limit := len(data) - pLen
	pos := 0
	for pos <= limit {
		rel := bytes.IndexByte(data[pos+anchorIdx:limit+anchorIdx+1], anchorByte)
		if rel < 0 {
			break
		}
		idx := pos + rel
		matched := true
		for j := 0; j < pLen; j++ {
			if mask[j] == 0xFF && data[idx+j] != pattern[j] {
				matched = false
				break
			}
		}
		if matched {
			if found >= 0 {
				return -1, false
			}
			found = idx
		}
		pos = idx + 1
	}
	if found < 0 {
		return -1, false
	}
	return found, true
}

func resolveRIPRelRVA(text []byte, textRVA uint32, matchOff, dispOff int) (uint32, bool) {
	if matchOff < 0 || dispOff < 0 || matchOff+dispOff+4 > len(text) {
		return 0, false
	}
	disp := int32(binary.LittleEndian.Uint32(text[matchOff+dispOff : matchOff+dispOff+4]))
	target := int64(textRVA) + int64(matchOff) + int64(dispOff) + 4 + int64(disp)
	if target <= 0 || target > 0x7FFFFFFF {
		return 0, false
	}
	return uint32(target), true
}

// resolveLatencyMemOffsetsFromText 从 .text 节字节解析所有确定的 RVA 和结构体偏移。
func resolveLatencyMemOffsetsFromText(text []byte, textRVA uint32) latencyMemOffsets {
	offsets := latencyMemOffsets{
		lobbyVecBegin:     0x180,
		lobbyVecEnd:       0x188,
		lobbyMemberStride: 0x60,
		lobbySlotOff:      0x28,
		onlineTableOff:    0xDC0,
		activeTableOff:    0xD40,
		charaNameOff:      0x34F8,
		charaSlotOff:      0x3524,
		charaIDOff:        0x3528,
		localNameOff:      0x434,
	}

	if pat, mask := parseLatencyAOB(aobLobbyMgrPtr); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok {
			if rva, ok := resolveRIPRelRVA(text, textRVA, off, 40); ok {
				offsets.lobbyMgrPtrRVA = rva
				offsets.hasLobby = true
			}
		}
	}
	if pat, mask := parseLatencyAOB(aobLobbyOwnerSlotFn); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok && off+51 < len(text) {
			vecBegin := binary.LittleEndian.Uint32(text[off+3 : off+7])
			vecEnd := binary.LittleEndian.Uint32(text[off+10 : off+14])
			stride := uint32(text[off+41])
			slotOff := uint32(text[off+50])
			if vecEnd > vecBegin && stride >= 0x60 && slotOff >= 0x20 && slotOff < stride {
				offsets.lobbyVecBegin = vecBegin
				offsets.lobbyVecEnd = vecEnd
				offsets.lobbyMemberStride = stride
				offsets.lobbySlotOff = slotOff
			}
		}
	}

	if pat, mask := parseLatencyAOB(aobSaveRootPtr); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok {
			if rva, ok := resolveRIPRelRVA(text, textRVA, off, 3); ok {
				offsets.saveRootRVA = rva
				offsets.hasSaveRoot = true
			}
		}
	}
	if pat, mask := parseLatencyAOB(aobSaveRootTables); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok && off+54 <= len(text) {
			onlineOff := binary.LittleEndian.Uint32(text[off+3 : off+7])
			activeOff := binary.LittleEndian.Uint32(text[off+50 : off+54])
			if onlineOff > 0 && activeOff > 0 {
				offsets.onlineTableOff = onlineOff
				offsets.activeTableOff = activeOff
			}
		}
	}
	if pat, mask := parseLatencyAOB(aobDeserializeProfile); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok && off+49 <= len(text) {
			nameOff := binary.LittleEndian.Uint32(text[off+16 : off+20])
			slotOff := binary.LittleEndian.Uint32(text[off+33 : off+37])
			idOff := binary.LittleEndian.Uint32(text[off+45 : off+49])
			if nameOff > 0 && slotOff > nameOff && idOff > slotOff {
				offsets.charaNameOff = nameOff
				offsets.charaSlotOff = slotOff
				offsets.charaIDOff = idOff
			}
		}
	}

	if pat, mask := parseLatencyAOB(aobLocalProfilePtr); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok {
			if rva, ok := resolveRIPRelRVA(text, textRVA, off, 3); ok {
				offsets.localProfilePtrRVA = rva
				offsets.hasLocalProfile = true
			}
		}
	}
	if pat, mask := parseLatencyAOB(aobLocalNameCase); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok && off+13 <= len(text) {
			rel := int32(binary.LittleEndian.Uint32(text[off+9 : off+13]))
			target := off + 13 + int(rel)
			if target >= 0 && target+7 <= len(text) &&
				text[target] == 0x48 && text[target+1] == 0x81 && text[target+2] == 0xC6 {
				localOff := binary.LittleEndian.Uint32(text[target+3 : target+7])
				if localOff > 0 && localOff < 0x10000 {
					offsets.localNameOff = localOff
				}
			}
		}
	}

	if pat, mask := parseLatencyAOB(aobSBASlotHandles); len(pat) > 0 {
		if off, ok := findLatencyAOBUnique(text, pat, mask); ok {
			sbaRVA, ok1 := resolveRIPRelRVA(text, textRVA, off, 10)
			entRVA, ok2 := resolveRIPRelRVA(text, textRVA, off, 21)
			if ok1 && ok2 {
				offsets.sbaSlotHandlesRVA = sbaRVA
				offsets.entityTableRVA = entRVA
				offsets.hasSBA = true
			}
		}
	}

	return offsets
}

// findPETextSection 解析 PE 头中的 .text 节 RVA 与大小。
func findPETextSection(hdr []byte) (uint32, uint32, bool) {
	if len(hdr) < 0x40 || hdr[0] != 'M' || hdr[1] != 'Z' {
		return 0, 0, false
	}
	peOff := int(binary.LittleEndian.Uint32(hdr[0x3C:0x40]))
	if peOff < 0x40 || peOff+24 > len(hdr) {
		return 0, 0, false
	}
	if hdr[peOff] != 'P' || hdr[peOff+1] != 'E' || hdr[peOff+2] != 0 || hdr[peOff+3] != 0 {
		return 0, 0, false
	}
	numSections := int(binary.LittleEndian.Uint16(hdr[peOff+6 : peOff+8]))
	optHdrSize := int(binary.LittleEndian.Uint16(hdr[peOff+20 : peOff+22]))
	secStart := peOff + 24 + optHdrSize
	if numSections <= 0 || numSections > 64 || secStart < 0 || secStart+numSections*40 > len(hdr) {
		return 0, 0, false
	}
	var fallbackRVA, fallbackSize uint32
	for i := 0; i < numSections; i++ {
		sec := hdr[secStart+i*40 : secStart+(i+1)*40]
		name := string(bytes.TrimRight(sec[0:8], "\x00"))
		vSize := binary.LittleEndian.Uint32(sec[8:12])
		vAddr := binary.LittleEndian.Uint32(sec[12:16])
		rawSize := binary.LittleEndian.Uint32(sec[16:20])
		chars := binary.LittleEndian.Uint32(sec[36:40])
		size := vSize
		if size == 0 {
			size = rawSize
		}
		if size == 0 || vAddr == 0 {
			continue
		}
		if name == ".text" {
			return vAddr, size, true
		}
		if fallbackRVA == 0 && chars&0x20000000 != 0 {
			fallbackRVA = vAddr
			fallbackSize = size
		}
	}
	if fallbackRVA != 0 {
		return fallbackRVA, fallbackSize, true
	}
	return 0, 0, false
}

func isValidUserPtr(addr uint64) bool {
	return addr >= latencyMinUserPtr && addr <= latencyMaxUserPtr
}

// cleanGameNickname 从 C 字符串或 UTF-8 字节里提取干净的玩家昵称。
// 与启发式堆扫描不同，确定性结构体里的昵称允许单字符、标点或纯数字，
// 只剔除控制字符和非法 UTF-8。
func cleanGameNickname(raw []byte) string {
	if nul := bytes.IndexByte(raw, 0); nul >= 0 {
		raw = raw[:nul]
	}
	if len(raw) == 0 || !utf8.Valid(raw) {
		return ""
	}
	text := strings.TrimSpace(string(raw))
	if text == "" || len(text) > 128 {
		return ""
	}
	for _, r := range text {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return ""
		}
	}
	return text
}

// parseLatencyMSVCString 解析 MSVC x64 std::string（32 字节 SSO 布局）。
func parseLatencyMSVCString(raw []byte, readHeap func(addr uintptr, size uint64) ([]byte, error)) string {
	if len(raw) < 0x20 {
		return ""
	}
	size := binary.LittleEndian.Uint64(raw[0x10:0x18])
	capVal := binary.LittleEndian.Uint64(raw[0x18:0x20])
	if size == 0 || size > 128 || capVal < size || capVal > 4096 {
		return ""
	}
	var data []byte
	if capVal >= 0x10 {
		if readHeap == nil {
			return ""
		}
		ptr := binary.LittleEndian.Uint64(raw[0x00:0x08])
		if !isValidUserPtr(ptr) {
			return ""
		}
		buf, err := readHeap(uintptr(ptr), size)
		if err != nil || uint64(len(buf)) < size {
			return ""
		}
		data = buf[:size]
	} else {
		data = raw[:size]
	}
	return cleanGameNickname(data)
}

// parseLatencyLobbyMember 解析单个 PlayFabLobbyMember（0x60 字节起）。
// 实测 +0x00 在活跃成员上为 0（非 valid 标志），有效成员由非空 16 位 EntityID 判定。
func parseLatencyLobbyMember(raw []byte, slotOff uint32, readHeap func(addr uintptr, size uint64) ([]byte, error)) (latencyMemLobbyMember, bool) {
	if len(raw) < 0x60 {
		return latencyMemLobbyMember{}, false
	}
	entityRaw := parseLatencyMSVCString(raw[0x08:0x28], readHeap)
	entityID := normalizeEntityID(entityRaw)
	if entityID == "" {
		return latencyMemLobbyMember{}, false
	}
	if slotOff < 0x28 || int(slotOff)+4 > len(raw) {
		slotOff = 0x28
	}
	slot := int(int32(binary.LittleEndian.Uint32(raw[slotOff : slotOff+4])))
	if slot < 0 || slot > 7 {
		slot = -1
	}
	joinSeq := int(int32(binary.LittleEndian.Uint32(raw[0x2C:0x30])))
	platformID := int(int32(binary.LittleEndian.Uint32(raw[0x30:0x34])))
	accountNum := binary.LittleEndian.Uint64(raw[0x38:0x40])
	account := ""
	if accountNum != 0 {
		account = strconv.FormatUint(accountNum, 10)
	}
	platformName := parseLatencyMSVCString(raw[0x40:0x60], readHeap)
	platform := latencyPlatformLabel(platformID)
	// 防御全零未同步的成员结构体（+0x30==0 且无账号/平台昵称）被误判为 Windows。
	if platformID == 0 && accountNum == 0 && platformName == "" {
		platform = ""
	}

	return latencyMemLobbyMember{
		EntityID:        entityID,
		Slot:            slot,
		JoinSeq:         joinSeq,
		Platform:        platform,
		PlatformAccount: account,
		PlatformName:    platformName,
		IsLocal:         raw[0x01] != 0,
		IsOwner:         raw[0x02] != 0,
	}, true
}

// isValidLatencyCharaEntry 校验 SaveRoot 中的 CharaData 是否为有效在线玩家（剔除 AI 队友与哨兵）。
func isValidLatencyCharaEntry(slot int32, charaID uint32, recordMode uint32, snapReadable bool, snapIsOnline uint32) bool {
	if slot < 0 || slot > 3 {
		return false
	}
	if charaID == 0 || charaID == latencyCharaSentinelID {
		return false
	}
	// record_mode == 5 是离线/AI 同伴，携带本机玩家名字，必须过滤。
	if recordMode == 5 {
		return false
	}
	// SigilList 快照可读且明确标为 is_online == 0，且不是联机远端写入(record_mode == 4)，视为 AI。
	if snapReadable && snapIsOnline == 0 && recordMode != 4 {
		return false
	}
	return true
}

// ── 实时进程内存直读 ──────────────────────────────────────────────────────────

func readMemBytes(h windows.Handle, addr uintptr, size int) ([]byte, error) {
	if addr == 0 || size <= 0 {
		return nil, fmt.Errorf("invalid read")
	}
	buf := make([]byte, size)
	var read uintptr
	if err := windows.ReadProcessMemory(h, addr, &buf[0], uintptr(size), &read); err != nil {
		return nil, err
	}
	if int(read) < size {
		return nil, fmt.Errorf("short read: %d/%d", read, size)
	}
	return buf, nil
}

func readMemU64(h windows.Handle, addr uintptr) (uint64, bool) {
	buf, err := readMemBytes(h, addr, 8)
	if err != nil {
		return 0, false
	}
	return binary.LittleEndian.Uint64(buf), true
}

func readMemU32(h windows.Handle, addr uintptr) (uint32, bool) {
	buf, err := readMemBytes(h, addr, 4)
	if err != nil {
		return 0, false
	}
	return binary.LittleEndian.Uint32(buf), true
}

func readLatencyTextSection(h windows.Handle, modBase uintptr) ([]byte, uint32, error) {
	hdr, err := readMemBytes(h, modBase, 0x1000)
	if err != nil {
		return nil, 0, err
	}
	textRVA, textSize, ok := findPETextSection(hdr)
	if !ok {
		return nil, 0, fmt.Errorf("PE .text section not found")
	}
	const maxTextSize = 128 << 20
	if textSize > maxTextSize {
		textSize = maxTextSize
	}
	text := make([]byte, textSize)
	const chunkSize = 4 << 20
	for off := uint32(0); off < textSize; off += chunkSize {
		n := uint32(chunkSize)
		if textSize-off < n {
			n = textSize - off
		}
		var read uintptr
		if err := windows.ReadProcessMemory(h, modBase+uintptr(textRVA)+uintptr(off), &text[off], uintptr(n), &read); err != nil {
			// 允许页尾短读，已读部分仍可参与扫描。
			if read == 0 {
				continue
			}
		}
	}
	return text, textRVA, nil
}

func (r *latencyMemReader) resolveOffsets(h windows.Handle, pid uint32, modBase uintptr) (latencyMemOffsets, bool) {
	r.mu.Lock()
	if r.pid == pid && r.modBase == modBase {
		if r.offsetsResolved {
			off := r.offsets
			r.mu.Unlock()
			return off, true
		}
		if time.Since(r.lastResolveAttempt) < latencyMemResolveRetryWait {
			r.mu.Unlock()
			return latencyMemOffsets{}, false
		}
	}
	r.mu.Unlock()

	text, textRVA, err := readLatencyTextSection(h, modBase)
	now := time.Now()
	if err != nil {
		r.mu.Lock()
		r.pid = pid
		r.modBase = modBase
		r.offsetsResolved = false
		r.lastResolveAttempt = now
		r.mu.Unlock()
		return latencyMemOffsets{}, false
	}
	offsets := resolveLatencyMemOffsetsFromText(text, textRVA)
	anyResolved := offsets.hasLobby || offsets.hasSaveRoot || offsets.hasLocalProfile || offsets.hasSBA

	r.mu.Lock()
	r.pid = pid
	r.modBase = modBase
	r.offsets = offsets
	r.offsetsResolved = anyResolved
	r.lastResolveAttempt = now
	r.mu.Unlock()
	return offsets, anyResolved
}

func (r *latencyMemReader) reset() {
	r.mu.Lock()
	r.pid = 0
	r.modBase = 0
	r.offsets = latencyMemOffsets{}
	r.offsetsResolved = false
	r.lastResolveAttempt = time.Time{}
	r.mu.Unlock()
}

// readLatencyMemorySnapshot 确定性地读取游戏内存中的大厅成员表与游戏内昵称表。
func readLatencyMemorySnapshot() latencyMemorySnapshot {
	snap := latencyMemorySnapshot{
		SlotInGameNames: map[int]string{},
	}
	pid, err := findProcessByName(gameExeName)
	if err != nil {
		latencyMem.reset()
		snap.Err = err.Error()
		return snap
	}
	snap.PID = pid

	h, err := windows.OpenProcess(windows.PROCESS_VM_READ|windows.PROCESS_QUERY_INFORMATION, false, pid)
	if err != nil {
		snap.Err = "OpenProcess: " + err.Error()
		return snap
	}
	defer windows.CloseHandle(h)

	modBase, err := getModuleBase(h)
	if err != nil {
		snap.Err = "getModuleBase: " + err.Error()
		return snap
	}

	offsets, ok := latencyMem.resolveOffsets(h, pid, modBase)
	if !ok {
		snap.Err = "AOB resolve failed"
		return snap
	}

	readHeap := func(addr uintptr, size uint64) ([]byte, error) {
		if size == 0 || size > 256 {
			return nil, fmt.Errorf("invalid size")
		}
		return readMemBytes(h, addr, int(size))
	}

	if offsets.hasLobby {
		snap.LobbyMembers = readLobbyPlayFabMembers(h, modBase, offsets, readHeap)
	}
	if offsets.hasLocalProfile {
		snap.LocalInGameName = readLocalProfileName(h, modBase, offsets)
	}
	if offsets.hasSaveRoot {
		readSaveRootInGameNames(h, modBase, offsets, readHeap, snap.SlotInGameNames)
	}
	if offsets.hasSBA && len(snap.SlotInGameNames) < 4 {
		readSBAInGameNames(h, modBase, offsets, readHeap, snap.SlotInGameNames)
	}

	return snap
}

func readLobbyPlayFabMembers(h windows.Handle, modBase uintptr, offsets latencyMemOffsets, readHeap func(uintptr, uint64) ([]byte, error)) []latencyMemLobbyMember {
	g, ok := readMemU64(h, modBase+uintptr(offsets.lobbyMgrPtrRVA))
	if !ok || !isValidUserPtr(g) {
		return nil
	}
	p1, ok := readMemU64(h, uintptr(g)+0x18)
	if !ok || !isValidUserPtr(p1) {
		return nil
	}
	lobby, ok := readMemU64(h, uintptr(p1)+0x68)
	if !ok || !isValidUserPtr(lobby) {
		return nil
	}
	begin, ok1 := readMemU64(h, uintptr(lobby)+uintptr(offsets.lobbyVecBegin))
	end, ok2 := readMemU64(h, uintptr(lobby)+uintptr(offsets.lobbyVecEnd))
	stride := uint64(offsets.lobbyMemberStride)
	if !ok1 || !ok2 || !isValidUserPtr(begin) || end <= begin || stride < 0x60 {
		return nil
	}
	span := end - begin
	if span%stride != 0 {
		return nil
	}
	count := span / stride
	if count == 0 || count > 16 {
		return nil
	}
	raw, err := readMemBytes(h, uintptr(begin), int(span))
	if err != nil {
		return nil
	}
	members := make([]latencyMemLobbyMember, 0, count)
	for i := uint64(0); i < count; i++ {
		elem := raw[i*stride : (i+1)*stride]
		if member, ok := parseLatencyLobbyMember(elem, offsets.lobbySlotOff, readHeap); ok {
			members = append(members, member)
		}
	}
	return members
}

func readLocalProfileName(h windows.Handle, modBase uintptr, offsets latencyMemOffsets) string {
	localProf, ok := readMemU64(h, modBase+uintptr(offsets.localProfilePtrRVA))
	if !ok || !isValidUserPtr(localProf) {
		return ""
	}
	buf, err := readMemBytes(h, uintptr(localProf)+uintptr(offsets.localNameOff), 64)
	if err != nil {
		return ""
	}
	return cleanGameNickname(buf)
}

func readSaveRootInGameNames(h windows.Handle, modBase uintptr, offsets latencyMemOffsets, readHeap func(uintptr, uint64) ([]byte, error), dst map[int]string) {
	saveRoot, ok := readMemU64(h, modBase+uintptr(offsets.saveRootRVA))
	if !ok || !isValidUserPtr(saveRoot) {
		return
	}
	// 先查在线表 (+0xDC0)，再查活跃表 (+0xD40) 补齐切换瞬间的空缺槽位。
	tables := []uint32{offsets.onlineTableOff, offsets.activeTableOff}
	for _, tableOff := range tables {
		for i := 0; i < 4; i++ {
			charaPtr, ok := readMemU64(h, uintptr(saveRoot)+uintptr(tableOff)+uintptr(i*0x20+0x18))
			if !ok || !isValidUserPtr(charaPtr) {
				continue
			}
			// 一次性读取 [charaNameOff .. charaIDOff+4] 区间（约 0x34 字节）。
			headSize := int(offsets.charaIDOff-offsets.charaNameOff) + 4
			if headSize < 0x34 || headSize > 0x200 {
				continue
			}
			headBuf, err := readMemBytes(h, uintptr(charaPtr)+uintptr(offsets.charaNameOff), headSize)
			if err != nil {
				continue
			}
			slotRel := int(offsets.charaSlotOff - offsets.charaNameOff)
			idRel := int(offsets.charaIDOff - offsets.charaNameOff)
			slot := int32(binary.LittleEndian.Uint32(headBuf[slotRel : slotRel+4]))
			charaID := binary.LittleEndian.Uint32(headBuf[idRel : idRel+4])
			if slot < 0 || slot > 3 {
				continue
			}
			if _, exists := dst[int(slot)]; exists {
				continue
			}

			// 读取嵌入式 PlayerRecord 校验 AI 队友：
			// SigilList* 在 charaNameOff + 0x5F38 (v2.1.1: 0x9430)，
			// record_mode 在 charaNameOff + 0x5F84 (v2.1.1: 0x947C)。
			recordMode, _ := readMemU32(h, uintptr(charaPtr)+uintptr(offsets.charaNameOff)+0x5F84)
			snapPtr, snapPtrOK := readMemU64(h, uintptr(charaPtr)+uintptr(offsets.charaNameOff)+0x5F38)
			var snapReadable bool
			var snapIsOnline uint32
			if snapPtrOK && isValidUserPtr(snapPtr) {
				if onlineVal, ok := readMemU32(h, uintptr(snapPtr)+0x1C8); ok {
					snapReadable = true
					snapIsOnline = onlineVal
				}
			}
			if !isValidLatencyCharaEntry(slot, charaID, recordMode, snapReadable, snapIsOnline) {
				continue
			}
			nameEnd := 0x29
			if nameEnd > slotRel {
				nameEnd = slotRel
			}
			name := cleanGameNickname(headBuf[:nameEnd])
			if name == "" && snapReadable && snapIsOnline != 0 {
				if strBuf, err := readMemBytes(h, uintptr(snapPtr)+0x208, 0x20); err == nil {
					name = parseLatencyMSVCString(strBuf, readHeap)
				}
			}
			if name != "" {
				dst[int(slot)] = name
			}
		}
	}
}

func readSBAInGameNames(h windows.Handle, modBase uintptr, offsets latencyMemOffsets, readHeap func(uintptr, uint64) ([]byte, error), dst map[int]string) {
	entTbl, ok := readMemU64(h, modBase+uintptr(offsets.entityTableRVA))
	if !ok || !isValidUserPtr(entTbl) {
		return
	}
	entPtrArr, ok1 := readMemU64(h, uintptr(entTbl)+0x20)
	entIDArr, ok2 := readMemU64(h, uintptr(entTbl)+0x48)
	if !ok1 || !ok2 || !isValidUserPtr(entPtrArr) || !isValidUserPtr(entIDArr) {
		return
	}
	handlesBuf, err := readMemBytes(h, modBase+uintptr(offsets.sbaSlotHandlesRVA), 4*0x18)
	if err != nil {
		return
	}
	for i := 0; i < 4; i++ {
		entry := handlesBuf[i*0x18 : (i+1)*0x18]
		idxPlus1 := binary.LittleEndian.Uint32(entry[0:4])
		entity := binary.LittleEndian.Uint64(entry[8:16])
		entID := binary.LittleEndian.Uint64(entry[16:24])
		if idxPlus1 == 0 || idxPlus1 > 65536 || !isValidUserPtr(entity) {
			continue
		}
		tableIdx := uintptr(idxPlus1-1) * 8
		gotEnt, ok1 := readMemU64(h, uintptr(entPtrArr)+tableIdx)
		gotID, ok2 := readMemU64(h, uintptr(entIDArr)+tableIdx)
		if !ok1 || !ok2 || gotEnt != entity || gotID != entID {
			continue
		}
		slotObj, ok := readMemU64(h, uintptr(entity)+0x58)
		if !ok || !isValidUserPtr(slotObj) {
			continue
		}
		slotRaw, ok := readMemU32(h, uintptr(slotObj)+0x14)
		if !ok {
			continue
		}
		slot := int(int32(slotRaw))
		if slot < 0 || slot > 3 {
			continue
		}
		if _, exists := dst[slot]; exists {
			continue
		}
		actor, ok := readMemU64(h, uintptr(entity)+0x70)
		if !ok || !isValidUserPtr(actor) {
			continue
		}
		snapPtr, ok := readMemU64(h, uintptr(actor)+0x153B0+0x5EA0)
		if !ok || !isValidUserPtr(snapPtr) {
			continue
		}
		isOnline, ok := readMemU32(h, uintptr(snapPtr)+0x1C8)
		if !ok || isOnline == 0 {
			continue
		}
		strBuf, err := readMemBytes(h, uintptr(snapPtr)+0x208, 0x20)
		if err != nil {
			continue
		}
		if name := parseLatencyMSVCString(strBuf, readHeap); name != "" {
			dst[slot] = name
		}
	}
}

// ── 兜底路径：按 EntityID 缓存的堆扫描（仅在 AOB 不可用时启用）────────────────

// latencyNameBlocklist 是「长得像昵称但其实不是昵称」的固定字符串（小写比较）。
var latencyNameBlocklist = map[string]struct{}{
	"member_platform":            {},
	"member_platform_account_id": {},
	"member_platform_user_name":  {},
	"title_player_account":       {},
	"deviceid":                   {},
	"devicemake":                 {},
	"devicemodel":                {},
	"devicetype":                 {},
	"appversion":                 {},
	"unknown":                    {},
	"steam":                      {},
	"steamdeck":                  {},
	"playstation4":               {},
	"playstation5":               {},
	"playstation":                {},
	"switch2":                    {},
	"windows":                    {},
	"xbox":                       {},
	"xboxone":                    {},
	"xboxseries":                 {},
	"true":                       {},
	"false":                      {},
	"null":                       {},
	"none":                       {},
}

type latencyNameVote struct {
	name  string
	votes int
}

type latencyCachedScanName struct {
	name string
	at   time.Time
}

type latencyNameResolver struct {
	mu         sync.Mutex
	refreshing bool
	resolved   map[string]latencyCachedScanName // 按 EntityID 粒度缓存，绝不因房间人数变化清空
	lastMiss   map[string]time.Time             // 未命中的 EntityID 冷却时间，避免频繁空扫
	pending    map[string]struct{}              // 扫描进行中新增的待查 EntityID
	stats      latencyNameScanStats
}

var latencyNames latencyNameResolver

// latencyNameTrace 打开后会打印每个锚点的判定过程，仅用于排查。
// 用环境变量 GBFR_LATENCY_NAME_TRACE=1 打开。
var latencyNameTrace = os.Getenv("GBFR_LATENCY_NAME_TRACE") != ""

// latencyNameTraceVerbose 连窗口内容一起打印（GBFR_LATENCY_NAME_TRACE_VERBOSE=1）。
var latencyNameTraceVerbose = os.Getenv("GBFR_LATENCY_NAME_TRACE_VERBOSE") != ""

// latencyNamesKey 把 entityID 列表规整成有序去重集合。
func latencyNamesKey(entityIDs []string) ([]string, string) {
	ids := make([]string, 0, len(entityIDs))
	seen := map[string]struct{}{}
	for _, id := range entityIDs {
		id = strings.ToUpper(strings.TrimSpace(id))
		if len(id) != 16 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, strings.Join(ids, ",")
}

// latencyGameNames 返回 entityID → 平台昵称（按 EntityID 粒度缓存）。
// 已有缓存的 EntityID 立刻返回，仅对缺失且超过重试冷却的 EntityID 触发后台扫描，
// 且空扫描结果绝不覆盖已解析出的名字。
func latencyGameNames(entityIDs []string) map[string]string {
	ids, _ := latencyNamesKey(entityIDs)
	if len(ids) == 0 {
		return nil
	}

	now := time.Now()
	latencyNames.mu.Lock()
	defer latencyNames.mu.Unlock()

	if latencyNames.resolved == nil {
		latencyNames.resolved = map[string]latencyCachedScanName{}
	}
	if latencyNames.lastMiss == nil {
		latencyNames.lastMiss = map[string]time.Time{}
	}
	if latencyNames.pending == nil {
		latencyNames.pending = map[string]struct{}{}
	}

	out := make(map[string]string, len(ids))
	missing := make([]string, 0, len(ids))
	for _, id := range ids {
		if entry, ok := latencyNames.resolved[id]; ok && entry.name != "" {
			out[id] = entry.name
			if now.Sub(entry.at) < latencyNameCacheTTL {
				continue
			}
		}
		if missAt, ok := latencyNames.lastMiss[id]; ok && now.Sub(missAt) < latencyNameMissRetryDelay {
			continue
		}
		missing = append(missing, id)
	}

	if len(missing) > 0 {
		if latencyNames.refreshing {
			for _, id := range missing {
				latencyNames.pending[id] = struct{}{}
			}
		} else {
			latencyNames.refreshing = true
			go runLatencyNameScanLoop(missing)
		}
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

func runLatencyNameScanLoop(initial []string) {
	batch := initial
	for len(batch) > 0 {
		names, stats := scanLatencyGameNames(batch, false)
		now := time.Now()

		latencyNames.mu.Lock()
		if latencyNames.resolved == nil {
			latencyNames.resolved = map[string]latencyCachedScanName{}
		}
		if latencyNames.lastMiss == nil {
			latencyNames.lastMiss = map[string]time.Time{}
		}
		for _, id := range batch {
			if name := strings.TrimSpace(names[id]); name != "" {
				latencyNames.resolved[id] = latencyCachedScanName{name: name, at: now}
				delete(latencyNames.lastMiss, id)
			} else {
				// 扫描失败/暂时找不到时绝不覆盖已有缓存，只记一次短冷却。
				latencyNames.lastMiss[id] = now
			}
			delete(latencyNames.pending, id)
		}
		latencyNames.stats = stats

		if len(latencyNames.pending) > 0 {
			next := make([]string, 0, len(latencyNames.pending))
			for id := range latencyNames.pending {
				next = append(next, id)
			}
			sort.Strings(next)
			latencyNames.pending = map[string]struct{}{}
			batch = next
		} else {
			latencyNames.refreshing = false
			batch = nil
		}
		latencyNames.mu.Unlock()
	}
}

// latencyGameNamesDebug 给自检/诊断用：同步扫一次，带上候选投票明细。
func latencyGameNamesDebug(entityIDs []string) (map[string]string, latencyNameScanStats) {
	ids, _ := latencyNamesKey(entityIDs)
	return scanLatencyGameNames(ids, true)
}

func seedLatencyScanCache(names map[string]string) {
	if len(names) == 0 {
		return
	}
	now := time.Now()
	latencyNames.mu.Lock()
	if latencyNames.resolved == nil {
		latencyNames.resolved = map[string]latencyCachedScanName{}
	}
	for id, name := range names {
		id = normalizeEntityID(id)
		name = strings.TrimSpace(name)
		if len(id) == 16 && name != "" {
			latencyNames.resolved[id] = latencyCachedScanName{name: name, at: now}
		}
	}
	latencyNames.mu.Unlock()
}

type latencyNameScanStats struct {
	scanned int64
	anchors int
	noisy   int
	elapsed time.Duration
	err     string
	tallies map[string][]latencyNameVote
}

// scanLatencyGameNames 扫描游戏进程内存，给每个 entityID 找一个平台昵称（仅兜底使用）。
func scanLatencyGameNames(ids []string, debug bool) (map[string]string, latencyNameScanStats) {
	started := time.Now()
	stats := latencyNameScanStats{}
	if len(ids) == 0 {
		return nil, stats
	}

	pid, err := findProcessByName(gameExeName)
	if err != nil {
		stats.err = err.Error()
		return nil, stats
	}
	h, err := windows.OpenProcess(windows.PROCESS_VM_READ|windows.PROCESS_QUERY_INFORMATION, false, pid)
	if err != nil {
		stats.err = "OpenProcess: " + err.Error()
		return nil, stats
	}
	defer windows.CloseHandle(h)

	type needleEntry struct {
		owner string
		bytes []byte
	}
	needles := make([]needleEntry, 0, len(ids)*2)
	for _, id := range ids {
		needles = append(needles, needleEntry{owner: id, bytes: []byte(id)})
		needles = append(needles, needleEntry{owner: id, bytes: []byte(strings.ToLower(id))})
	}

	votes := make(map[string]map[string]int, len(ids))
	cleanCount := make(map[string]int, len(ids))
	for _, id := range ids {
		votes[id] = map[string]int{}
	}

	windowBack := make([]byte, latencyNameWinBack)
	windowFwd := make([]byte, latencyNameWinFwd)
	cleanChecks := 0
	totalChecks := 0

	evaluate := func(owner string, anchor uintptr) {
		if cleanChecks >= latencyNameMaxCleanChecks || totalChecks >= latencyNameMaxTotalChecks {
			return
		}
		totalChecks++
		var read uintptr
		if err := windows.ReadProcessMemory(h, anchor-uintptr(latencyNameWinBack), &windowBack[0], uintptr(len(windowBack)), &read); err != nil || read != uintptr(len(windowBack)) {
			return
		}
		if err := windows.ReadProcessMemory(h, anchor, &windowFwd[0], uintptr(len(windowFwd)), &read); err != nil {
			return
		}
		if bytes.IndexByte(windowBack, '"') >= 0 || bytes.IndexByte(windowBack, '{') >= 0 || bytes.IndexByte(windowBack, ':') >= 0 {
			stats.noisy++
			return
		}
		for _, other := range ids {
			if other == owner {
				continue
			}
			if bytes.Contains(windowBack, []byte(other)) || bytes.Contains(windowBack, []byte(strings.ToLower(other))) {
				stats.noisy++
				return
			}
		}
		cleanChecks++
		name, offset, weight := latencyNameMatch(windowBack)
		if name == "" {
			stats.noisy++
			return
		}
		if latencyNameTrace {
			fmt.Printf("[trace] %s @0x%X offset=0x%X name=%q weight=%d\n", owner, anchor, offset, name, weight)
			if latencyNameTraceVerbose {
				fmt.Printf("%s\n", latencyNameTraceWindow(windowBack))
			}
		}
		votes[owner][name] += weight
		cleanCount[owner]++
	}

	buf := make([]byte, latencyNameChunk)
	mbi := memoryBasicInformation{}
	mbiSize := unsafe.Sizeof(mbi)
	var scanned int64
	var addr uintptr
scanLoop:
	for addr < 1<<47 {
		ret, _, _ := procVirtualQueryEx.Call(uintptr(h), addr, uintptr(unsafe.Pointer(&mbi)), mbiSize)
		if ret == 0 {
			break
		}
		base := mbi.BaseAddress
		size := mbi.RegionSize
		if size == 0 {
			break
		}
		if latencyNameReadable(mbi.State, mbi.Protect) && mbi.Type != 0x40000 {
			var off uintptr
			for off < size {
				n := uintptr(len(buf))
				if size-off < n {
					n = size - off
				}
				chunk := buf[:n]
				var read uintptr
				if err := windows.ReadProcessMemory(h, base+off, &chunk[0], n, &read); err == nil && read >= 16 {
					got := chunk[:read]
					chunkBase := base + off
					for index := range needles {
						needle := needles[index]
						if cleanCount[needle.owner] >= latencyNameMaxAnchors {
							continue
						}
						pos := 0
						for {
							found := bytes.Index(got[pos:], needle.bytes)
							if found < 0 {
								break
							}
							anchor := chunkBase + uintptr(pos+found)
							if anchor >= latencyNameWinBack {
								evaluate(needle.owner, anchor)
							}
							if cleanCount[needle.owner] >= latencyNameMaxAnchors ||
								cleanChecks >= latencyNameMaxCleanChecks ||
								totalChecks >= latencyNameMaxTotalChecks {
								break
							}
							pos += found + 1
						}
					}
				}
				off += n
				scanned += int64(n)
				complete := true
				for _, id := range ids {
					if cleanCount[id] < latencyNameEarlyStop {
						complete = false
						break
					}
				}
				if complete || cleanChecks >= latencyNameMaxCleanChecks || totalChecks >= latencyNameMaxTotalChecks {
					break scanLoop
				}
			}
		}
		next := base + size
		if next <= base {
			break
		}
		addr = next
	}

	result := make(map[string]string, len(votes))
	used := map[string]string{}
	for _, owner := range ids {
		tally := votes[owner]
		if len(tally) == 0 {
			continue
		}
		ordered := make([]latencyNameVote, 0, len(tally))
		for name, count := range tally {
			ordered = append(ordered, latencyNameVote{name: name, votes: count})
		}
		sort.SliceStable(ordered, func(i, j int) bool {
			if ordered[i].votes != ordered[j].votes {
				return ordered[i].votes > ordered[j].votes
			}
			return ordered[i].name < ordered[j].name
		})
		stats.anchors += cleanCount[owner]
		if debug {
			if stats.tallies == nil {
				stats.tallies = map[string][]latencyNameVote{}
			}
			if len(ordered) > 6 {
				ordered = ordered[:6]
			}
			stats.tallies[owner] = ordered
		}
		best := ordered[0]
		if best.votes < latencyNameMinVotes {
			continue
		}
		if previous, clash := used[best.name]; clash && previous != owner {
			delete(result, previous)
			continue
		}
		result[owner] = best.name
		used[best.name] = owner
	}

	stats.scanned = scanned
	stats.elapsed = time.Since(started)
	return result, stats
}

// latencyNameTraceWindow 把窗口渲染成一行便于人工核对的文本：0x00 显示成 ·
func latencyNameTraceWindow(window []byte) string {
	builder := strings.Builder{}
	for _, b := range window {
		switch {
		case b == 0:
			builder.WriteByte('·')
		case b >= 0x20 && b < 0x7F:
			builder.WriteByte(b)
		default:
			builder.WriteByte('#')
		}
	}
	return builder.String()
}

func latencyNameReadable(state uint32, protect uint32) bool {
	if state != 0x1000 { // MEM_COMMIT
		return false
	}
	if protect&0x100 != 0 { // PAGE_GUARD
		return false
	}
	switch protect & 0xFF {
	case 0x04, 0x08: // PAGE_READWRITE / PAGE_WRITECOPY：成员属性块只在堆上
		return true
	}
	return false
}

// latencyNameMatch 在锚点之前的那段内存里找一个「贴着 entityID 的昵称」。
func latencyNameMatch(window []byte) (string, int, int) {
	bestName := ""
	bestOffset := -1
	bestWeight := 0
	start := 0
	for start < len(window) {
		end := bytes.IndexByte(window[start:], 0)
		if end < 0 {
			end = len(window) - start
		}
		segment := window[start : start+end]
		segmentEnd := start + end
		if name := latencyNameCleanSegment(segment); name != "" {
			weight := 0
			gap := len(window) - segmentEnd
			if gap >= 0x10 && gap <= 0x100 && latencyNameAllZero(window[segmentEnd:]) && gap >= len(segment)+1 {
				weight = 2 // 定长字段 + 尾部补零
			}
			if gap >= 0x10 && gap <= 0x28 {
				if start >= 8 && window[start-5] == 0x60 {
					weight = 2 // 紧贴 entityID 块，且块头特征命中
				} else if weight == 0 {
					weight = 1
				}
			}
			if weight > bestWeight || (weight == bestWeight && start > bestOffset) {
				bestWeight = weight
				bestOffset = start
				bestName = name
			}
		}
		start = segmentEnd + 1
	}
	if bestWeight == 0 {
		return "", -1, 0
	}
	return bestName, bestOffset, bestWeight
}

func latencyNameAllZero(data []byte) bool {
	for _, b := range data {
		if b != 0 {
			return false
		}
	}
	return true
}

// latencyNameCleanSegment 判断一段 0x00 终止的字节像不像玩家昵称。
func latencyNameCleanSegment(segment []byte) string {
	if len(segment) < 2 || len(segment) > 40 {
		return ""
	}
	if !utf8.Valid(segment) {
		return ""
	}
	text := strings.TrimSpace(string(segment))
	if text == "" || utf8.RuneCountInString(text) > 20 {
		return ""
	}
	first := true
	hasAlnum := false
	for _, r := range text {
		if !unicode.IsPrint(r) || unicode.IsControl(r) {
			return ""
		}
		switch r {
		case '"', '{', '}', ':', ',', '\\', '/', '[', ']', '<', '>', '|', '=':
			return ""
		}
		if first {
			if unicode.IsPunct(r) || unicode.IsSpace(r) {
				return ""
			}
			first = false
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasAlnum = true
		}
	}
	if !hasAlnum {
		return ""
	}
	if latencyNameLooksLikeID(text) {
		return ""
	}
	if _, blocked := latencyNameBlocklist[strings.ToLower(text)]; blocked {
		return ""
	}
	return text
}

// latencyNameLooksLikeID 过滤掉纯数字（平台账号 ID）和纯十六进制串（实体ID/哈希）。
func latencyNameLooksLikeID(text string) bool {
	allDigits := true
	allHex := len(text) >= 8
	for _, r := range text {
		if r < '0' || r > '9' {
			allDigits = false
		}
		isHex := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
		if !isHex {
			allHex = false
		}
	}
	if allDigits {
		return true
	}
	return allHex
}
