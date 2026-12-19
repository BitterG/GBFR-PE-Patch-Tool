//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

// 延迟显示：数据来自同作者的 GBFR Lobby Browser 插件（游戏进程内 HTTP 桥）。
// 为什么不在本工具里直接读：Party 的 RTT 只能通过 PartyWin 的
// PartyNetworkGetNetworkStatistics / PartyEndpointGetEndpointStatistics 拿到，
// 必须运行在游戏进程内；本工具目前没有那条注入通道，而大厅浏览器插件已经具备。
//
// ── 名称对应关系（重要）────────────────────────────────────────────────────
// 桥能直接证明的只有下面这些：
//  1. /party 的每个 peer 有 entity_id（PlayFab 实体ID，例如 F7636E318D366FF4）
//     和 unique_id（本机视角的 Party 端点创建序号，**不是**入房顺序）。
//  2. /health 的 lobby_props.id_container 给出「槽位 → 实体ID → 入房序号」，
//     这才是玩家在游戏房间里的槽位与加入先后，因此 peer ↔ 槽位 是确定的。
//     注意插件把属性值截断到 71 字节，最后一个槽位的实体ID可能只剩前缀，
//     所以匹配同时支持“前缀”比较。
//  3. lobby_props.leader_name 是房主的【游戏内昵称】（例如 Nex），
//     member_platform_user_name 只是【平台昵称】（例如 Steam 名字 Chiyo），
//     两者经常不同。
//  4. 房主 = 入房序号最小的那个槽位（房主创建房间，序号为 1）。
//     早期版本用「Party unique_id 最小」判房主，会把后来加入的端点认成房主，
//     进而把 leader_name 挂到别人头上 —— 这是必须避免的错误。
//  5. 成员属性（member_props）只有平台三件套、且按句柄缓存，非房主玩家的
//     entityID ↔ 昵称 对应关系拿不到；这部分由 latency_names_windows.go
//     从游戏进程内存里补齐（游戏自己的组队列表必须知道每个端点的昵称）。
const (
	latencyBridgeDefaultURL     = "http://127.0.0.1:28810"
	latencyBridgeTimeout        = 1500 * time.Millisecond
	latencyBridgeFallbackTimout = 350 * time.Millisecond
	latencySnapshotCacheTTL     = 700 * time.Millisecond
	latencyOverlayInterval      = time.Second

	latencySteamID64Base = uint64(76561197960265728)
)

// LatencyPeer 是悬浮窗 / 页面里的一行。
type LatencyPeer struct {
	// Name 是主窗口展示用的完整名字：同时有游戏内昵称与平台昵称时为「游戏内名（平台名）」，
	// 仅有一个时返回该名字，都没有时为空字符串。
	Name string `json:"name"`
	// InGameName 是玩家的游戏内昵称（悬浮窗默认展示）。
	InGameName string `json:"inGameName,omitempty"`
	// PlatformName 是玩家的平台昵称（如 Steam / PSN 名字）。
	PlatformName string `json:"platformName,omitempty"`
	RTTMs        int    `json:"rttMs"`
	Relay        bool   `json:"relay"`
	State        string `json:"state"`
	Platform     string `json:"platform"`
	Local        bool   `json:"local"`
	Leader       bool   `json:"leader"`
	NameSource   string `json:"nameSource,omitempty"`
	EntityID     string `json:"entityId,omitempty"`
	UniqueID     uint32 `json:"uniqueId"`
	Slot         int    `json:"slot"`
	AccountHint  string `json:"accountHint,omitempty"`
}

// LatencyMember 是大厅成员名册里的一条（平台昵称 / 账号 / 所在槽位）。
type LatencyMember struct {
	Platform     string `json:"platform"`
	Account      string `json:"account"`
	Name         string `json:"name"`
	InGameName   string `json:"inGameName,omitempty"`
	PlatformName string `json:"platformName,omitempty"`
	Slot         int    `json:"slot"`
	Local        bool   `json:"local"`
	Leader       bool   `json:"leader"`
}

// LatencySnapshot 是前端轮询用的整份快照。
type LatencySnapshot struct {
	OK              bool            `json:"ok"`
	Error           string          `json:"error,omitempty"`
	Source          string          `json:"source,omitempty"`
	BridgeURL       string          `json:"bridgeUrl"`
	BridgeReady     bool            `json:"bridgeReady"`
	InParty         bool            `json:"inParty"`
	Region          string          `json:"region"`
	RelayRTTMs      int             `json:"relayRttMs"`
	ConnectionState string          `json:"connectionState"`
	HostName        string          `json:"hostName"`
	HostPlatform    string          `json:"hostPlatform,omitempty"`
	LocalIsHost     bool            `json:"localIsHost"`
	PlayerCount     int             `json:"playerCount"`
	SlotCount       int             `json:"slotCount"`
	Players         []LatencyPeer   `json:"players"`
	Members         []LatencyMember `json:"members"`
	UpdatedAt       string          `json:"updatedAt"`
}

type latencyBridgePeer struct {
	Local           bool   `json:"local"`
	EntityID        string `json:"entity_id"`
	UniqueID        uint32 `json:"unique_id"`
	RTTMs           int    `json:"rtt_ms"`
	ConnectionState string `json:"connection_state"`
	IsRelay         bool   `json:"is_relay"`
	ConnectionType  string `json:"connection_type"`
}

type latencyBridgeParty struct {
	OK              bool                `json:"ok"`
	PartyHooked     bool                `json:"party_hooked"`
	InNetwork       bool                `json:"in_network"`
	ConnectionState string              `json:"connection_state"`
	Region          string              `json:"region"`
	RelayRTTMs      int                 `json:"relay_rtt_ms"`
	LocalEntityID   string              `json:"local_entity_id"`
	Peers           []latencyBridgePeer `json:"peers"`
}

type latencyBridgeProp struct {
	K       string `json:"k"`
	V       string `json:"v"`
	N       int64  `json:"n"`
	AgeMs   int64  `json:"age_ms"`
	FirstMs int64  `json:"first_ms"`
}

type latencyBridgeHealth struct {
	Build      string `json:"build"`
	LobbyProbe struct {
		Installed   bool                `json:"installed"`
		MemberCalls int64               `json:"member_calls"`
		LocalSlot   int                 `json:"local_slot"`
		LobbyProps  []latencyBridgeProp `json:"lobby_props"`
		MemberProps []latencyBridgeProp `json:"member_props"`
	} `json:"lobby_probe"`
}

// latencyMemberName 是成员的“平台三件套”加上（若探针能枚举到）其它昵称键。
type latencyMemberName struct {
	Platform string
	Account  string
	Name     string
	InGame   string
	FirstMs  int64
	Seq      int
	// Handles 是这条账号被几个不同的成员句柄读到。
	// 房主会被 PFLobbyGetOwner 和成员列表各读一次，所以 Handles>=2 的就是房主账号。
	Handles int
}

// latencyInGameNameKeys 是可能的“游戏内昵称”属性键，按优先级排列。
// 目前 PlayFab 只提供平台三件套，这里保留以便将来插件补字段时自动生效。
var latencyInGameNameKeys = []string{
	"player_name",
	"playerName",
	"name",
	"nickname",
	"user_name",
	"display_name",
	"leader_name",
	"chara_name",
}

// ── 基础工具 ────────────────────────────────────────────────────────────────

func (a *App) latencyBridgeURL() string {
	url := strings.TrimSpace(a.config.LatencyBridgeURL)
	if url == "" {
		url = latencyBridgeDefaultURL
	}
	return strings.TrimRight(url, "/")
}

func latencyHTTPGetJSON(url string, out any) error {
	return latencyHTTPGetJSONTimeout(url, latencyBridgeTimeout, out)
}

func latencyHTTPGetJSONTimeout(url string, timeout time.Duration, out any) error {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// splitPartyEntityID 把 "Steam:7656119..." 拆成平台与账号 ID。
func splitPartyEntityID(entityID string) (platform string, account string) {
	entityID = strings.TrimSpace(entityID)
	if entityID == "" {
		return "", ""
	}
	if index := strings.Index(entityID, ":"); index > 0 {
		return entityID[:index], entityID[index+1:]
	}
	return "", entityID
}

// normalizeEntityID 统一成大写、去掉平台前缀，用于跟 id_container 里的实体ID比较。
func normalizeEntityID(entityID string) string {
	entityID = strings.TrimSpace(entityID)
	if entityID == "" {
		return ""
	}
	// "title_player_account:B0C0..." / "Steam:7656..." 都取最后一段。
	if index := strings.LastIndex(entityID, ":"); index >= 0 && index+1 < len(entityID) {
		entityID = entityID[index+1:]
	}
	return strings.ToUpper(strings.TrimSpace(entityID))
}

// formatLatencyName 组合成「游戏内昵称（平台昵称）」；只要两者均已知就统一保留括号形式
// （即便游戏内外同名，主窗口也明确标出两者）；缺省其一时降级为已知的那个。
func formatLatencyName(inGame, platform string) string {
	inGame = strings.TrimSpace(inGame)
	platform = strings.TrimSpace(platform)
	switch {
	case inGame != "" && platform != "":
		return inGame + "（" + platform + "）"
	case inGame != "":
		return inGame
	default:
		return platform
	}
}

func latencyPropValue(props []latencyBridgeProp, key string) string {
	for _, prop := range props {
		if prop.K == key {
			return strings.TrimSpace(prop.V)
		}
	}
	return ""
}

// latencyPlatformLabel 把 lobby_props.leader_platform / PlayFabLobbyMember +0x30 的枚举值翻成平台名，
// 与游戏 v2.1.1（0xaf0030）一致：0=Windows, 1=Steam, 2=PS4, 3=PS5, 5=Switch 2（4 未使用，-1 未知）。
func latencyPlatformLabel(id int) string {
	switch id {
	case 0:
		return "Windows"
	case 1:
		return "Steam"
	case 2:
		return "PS4"
	case 3:
		return "PS5"
	case 5:
		return "Switch 2"
	default:
		return ""
	}
}

// latencyPlatformID 把成员属性里的平台名翻回枚举值（用于交叉校验，未知返回 -1）。
func latencyPlatformID(label string) int {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "windows":
		return 0
	case "steam":
		return 1
	case "playstation4", "ps4":
		return 2
	case "playstation5", "ps5":
		return 3
	case "switch2", "switch 2", "ns2":
		return 5
	default:
		return -1
	}
}

// findLeaderMember 在名册里找房主那一行：平台昵称必须等于 leader_name，
// 且平台与 leader_platform 一致（未知平台时只比名字）。
// 找不到就返回 -1 —— 宁可名册里不标房主，也不把别人标成房主。
func findLeaderMember(members []latencyMemberName, leaderName, leaderPlatform string) int {
	leaderName = strings.TrimSpace(leaderName)
	if leaderName == "" {
		return -1
	}
	wantPlatformID := latencyPlatformID(leaderPlatform)
	for index, member := range members {
		if !strings.EqualFold(strings.TrimSpace(member.Name), leaderName) &&
			!strings.EqualFold(strings.TrimSpace(member.InGame), leaderName) {
			continue
		}
		if wantPlatformID >= 0 && latencyPlatformID(member.Platform) != wantPlatformID {
			continue
		}
		return index
	}
	return -1
}

// ── 大厅数据解析 ────────────────────────────────────────────────────────────

// latencySlotEntry 是 id_container 里的一项：槽位 → 实体ID + 该成员的入房顺序。
// 入房顺序（第三段）是「谁先在这个房间里」的唯一证据：
// 房主创建房间，所以它的序号最小（实测为 1）。
type latencySlotEntry struct {
	Entity  string
	JoinSeq int
	HasSeq  bool
}

// parseLobbySlotEntries 解析 lobby 属性 id_container：
// 形如 "10 0:86F865409655059B:1 1:DABA2FB37C18FFB9:5 2:7BF77D09A415A364:3 3:F763"。
// 插件把属性值截断在 71 字节，所以最后一项可能只有实体ID前缀 —— 原样保留。
func parseLobbySlotEntries(health latencyBridgeHealth) map[int]latencySlotEntry {
	result := map[int]latencySlotEntry{}
	raw := ""
	for _, prop := range health.LobbyProbe.LobbyProps {
		if prop.K == "id_container" {
			raw = strings.TrimSpace(prop.V)
			break
		}
	}
	if raw == "" {
		return result
	}
	for _, token := range strings.Fields(raw) {
		parts := strings.Split(token, ":")
		if len(parts) < 2 {
			continue
		}
		slot, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || slot < 0 || slot > 7 {
			continue
		}
		entityID := strings.ToUpper(strings.TrimSpace(parts[1]))
		if entityID == "" {
			continue
		}
		entry := latencySlotEntry{Entity: entityID}
		if len(parts) >= 3 {
			if seq, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && seq > 0 {
				entry.JoinSeq = seq
				entry.HasSeq = true
			}
		}
		result[slot] = entry
	}
	return result
}

// parseLobbySlotEntityIDs 只取槽位 → 实体ID 的映射（调试接口用）。
func parseLobbySlotEntityIDs(health latencyBridgeHealth) map[int]string {
	entries := parseLobbySlotEntries(health)
	result := make(map[int]string, len(entries))
	for slot, entry := range entries {
		result[slot] = entry.Entity
	}
	return result
}

// latencyHostSlotEntity 用 id_container 的入房顺序找房主端点的实体ID。
// 序号最小的那一槽就是房主；拿不到序号时返回空串，由调用方回退到旧判据。
func latencyHostSlotEntity(entries map[int]latencySlotEntry) string {
	bestEntity := ""
	bestSeq := 0
	for _, entry := range entries {
		if !entry.HasSeq || entry.Entity == "" {
			continue
		}
		if bestEntity == "" || entry.JoinSeq < bestSeq {
			bestEntity = entry.Entity
			bestSeq = entry.JoinSeq
		}
	}
	return bestEntity
}

// latencySlotEntityMatches 判断 peer 的实体ID是否属于某个槽位。
// id_container 可能被截断（例如只剩 "868"），所以短的一侧做前缀比较；
// 为防止更短的碎片误匹配，短侧至少要有 3 个字符（64K 分之一的碰撞概率，
// 而且在 4 人房间里还要同时撞上同一个槽位，实际不会发生）。
func latencySlotEntityMatches(slotEntity, peerEntity string) bool {
	slotEntity = strings.ToUpper(strings.TrimSpace(slotEntity))
	peerEntity = strings.ToUpper(strings.TrimSpace(peerEntity))
	if slotEntity == "" || peerEntity == "" {
		return false
	}
	if slotEntity == peerEntity {
		return true
	}
	shorter, longer := slotEntity, peerEntity
	if len(shorter) > len(longer) {
		shorter, longer = longer, shorter
	}
	if len(shorter) < 3 {
		return false
	}
	return strings.HasPrefix(longer, shorter)
}

// peerSlot 返回 peer 在房间里的槽位（0 基），找不到返回 -1。
func peerSlot(slots map[int]string, entityID string) int {
	peerKey := normalizeEntityID(entityID)
	if peerKey == "" {
		return -1
	}
	bestSlot := -1
	bestLen := 0
	for slot, slotEntity := range slots {
		if !latencySlotEntityMatches(slotEntity, peerKey) {
			continue
		}
		// 多个槽位都“前缀匹配”时取匹配长度最长的那个。
		if len(slotEntity) > bestLen {
			bestLen = len(slotEntity)
			bestSlot = slot
		}
	}
	return bestSlot
}

// orderedLatencyMembers 把成员属性聚合成名册；顺序沿用探针记录顺序（仅用于展示，
// 不再用于“按位置贴名字”）。repeat 的同一账号只保留第一次出现。
func orderedLatencyMembers(health latencyBridgeHealth) []latencyMemberName {
	byHandle := map[string]*latencyMemberName{}
	order := make([]string, 0, 8)

	for _, prop := range health.LobbyProbe.MemberProps {
		// 注意：不能用 age_ms 判断“上一个房间的残留”。插件在加入新房间时会清空探针，
		// 而房间长时间没有状态变化时 age_ms 会一直变大（实测 >800s），
		// 按 age 过滤会把整个房间的名册丢光。
		key := prop.K
		handle := ""
		if index := strings.LastIndex(key, "@"); index > 0 {
			handle = key[index+1:]
			key = key[:index]
		}
		if handle == "" {
			continue
		}
		entry := byHandle[handle]
		if entry == nil {
			entry = &latencyMemberName{FirstMs: prop.FirstMs, Seq: len(order)}
			byHandle[handle] = entry
			order = append(order, handle)
		}
		switch key {
		case "member_platform":
			entry.Platform = strings.TrimSpace(prop.V)
		case "member_platform_account_id":
			entry.Account = strings.TrimSpace(prop.V)
		case "member_platform_user_name":
			entry.Name = strings.TrimSpace(prop.V)
		default:
			if entry.InGame == "" {
				for _, candidate := range latencyInGameNameKeys {
					if key == candidate && strings.TrimSpace(prop.V) != "" {
						entry.InGame = strings.TrimSpace(prop.V)
						break
					}
				}
			}
		}
	}

	members := make([]latencyMemberName, 0, len(order))
	seenAccounts := map[string]struct{}{}
	seenNames := map[string]struct{}{}
	handleCount := map[string]int{}
	for _, handle := range order {
		if entry := byHandle[handle]; entry != nil && entry.Account != "" {
			handleCount[entry.Account]++
		}
	}
	for _, handle := range order {
		entry := byHandle[handle]
		if entry == nil || (entry.Name == "" && entry.Account == "") {
			continue
		}
		if entry.Account != "" {
			if _, duplicated := seenAccounts[entry.Account]; duplicated {
				continue
			}
			seenAccounts[entry.Account] = struct{}{}
		} else if entry.Name != "" {
			key := strings.ToLower(entry.Name)
			if _, duplicated := seenNames[key]; duplicated {
				continue
			}
			seenNames[key] = struct{}{}
		}
		kept := *entry
		kept.Handles = handleCount[entry.Account]
		members = append(members, kept)
	}
	return members
}

// collectLatencyNames 返回 账号ID → 成员 的映射（调试/测试用）。
func collectLatencyNames(health latencyBridgeHealth) map[string]latencyMemberName {
	members := orderedLatencyMembers(health)
	result := make(map[string]latencyMemberName, len(members))
	for _, member := range members {
		if member.Account != "" {
			result[member.Account] = member
		}
	}
	return result
}

// latencyLocalAccountID 读取本机 Steam 活跃账号（SteamID64）。
// 这是“自己是谁”的唯一确定来源：Windows 注册表里 Steam 记录的就是登录中的账号。
func (a *App) latencyLocalAccountID() string {
	a.latencyLocalMu.Lock()
	defer a.latencyLocalMu.Unlock()
	if a.latencyLocalChecked {
		return a.latencyLocalAccount
	}
	a.latencyLocalChecked = true
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam\ActiveProcess`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("ActiveUser")
	if err != nil || value == 0 {
		return ""
	}
	a.latencyLocalAccount = strconv.FormatUint(uint64(value)+latencySteamID64Base, 10)
	return a.latencyLocalAccount
}

// ── 持久化身份缓存（跨任务↔大厅切换不掉回「未识别」）─────────────────────────

const (
	latencyIdentityTTL     = 10 * time.Minute
	latencyIdentityMaxSize = 64
)

type latencyIdentityEntry struct {
	InGameName   string
	PlatformName string
	Platform     string
	AccountHint  string
	LastSeen     time.Time
}

// latencyIdentityCache 按全局唯一的 PlayFab EntityID 记忆已解析出的玩家身份。
// 这样任务结束回大厅、房间成员瞬时重连或 SaveRoot 切表时，不会把已知玩家打回「未识别」；
// 而若某槽位换了新玩家，新玩家拥有不同的 EntityID，绝不会串用旧玩家的缓存。
type latencyIdentityCache struct {
	mu      sync.Mutex
	entries map[string]latencyIdentityEntry
}

var latencyIdentities latencyIdentityCache

func (c *latencyIdentityCache) applyAndRemember(snapshot LatencySnapshot, now time.Time) LatencySnapshot {
	if now.IsZero() {
		now = time.Now()
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.entries == nil {
		c.entries = map[string]latencyIdentityEntry{}
	}
	for key, entry := range c.entries {
		if now.Sub(entry.LastSeen) > latencyIdentityTTL {
			delete(c.entries, key)
		}
	}

	for index := range snapshot.Players {
		player := &snapshot.Players[index]
		key := normalizeEntityID(player.EntityID)
		if key == "" {
			continue
		}
		cached, hasCached := c.entries[key]
		hadLiveName := strings.TrimSpace(player.InGameName) != "" ||
			strings.TrimSpace(player.PlatformName) != "" ||
			strings.TrimSpace(player.Name) != ""

		restored := false
		if hasCached {
			if strings.TrimSpace(player.InGameName) == "" && cached.InGameName != "" {
				player.InGameName = cached.InGameName
				restored = true
			}
			if strings.TrimSpace(player.PlatformName) == "" && cached.PlatformName != "" {
				player.PlatformName = cached.PlatformName
				restored = true
			}
			if strings.TrimSpace(player.Platform) == "" && cached.Platform != "" {
				player.Platform = cached.Platform
			}
			if strings.TrimSpace(player.AccountHint) == "" && cached.AccountHint != "" {
				player.AccountHint = cached.AccountHint
			}
			if restored {
				player.Name = formatLatencyName(player.InGameName, player.PlatformName)
				if !hadLiveName && player.Name != "" {
					player.NameSource = "cache"
				}
			}
		}

		updated := cached
		if v := strings.TrimSpace(player.InGameName); v != "" {
			updated.InGameName = v
		}
		if v := strings.TrimSpace(player.PlatformName); v != "" {
			updated.PlatformName = v
		}
		if v := strings.TrimSpace(player.Platform); v != "" {
			updated.Platform = v
		}
		if v := strings.TrimSpace(player.AccountHint); v != "" {
			updated.AccountHint = v
		}
		updated.LastSeen = now
		if updated.InGameName != "" || updated.PlatformName != "" || updated.Platform != "" || updated.AccountHint != "" {
			c.entries[key] = updated
		}
	}

	// 回填房主汇总字段与名册（避免 /health 瞬时丢失 lobby_props 时顶部房主卡片变空）。
	for _, player := range snapshot.Players {
		if !player.Leader {
			continue
		}
		if strings.TrimSpace(snapshot.HostName) == "" {
			if player.InGameName != "" {
				snapshot.HostName = player.InGameName
			} else if player.PlatformName != "" {
				snapshot.HostName = player.PlatformName
			}
		}
		if strings.TrimSpace(snapshot.HostPlatform) == "" && player.Platform != "" {
			snapshot.HostPlatform = player.Platform
		}
		break
	}

	// 若缓存条目超出上限，淘汰最久未见的记录。
	for len(c.entries) > latencyIdentityMaxSize {
		oldestKey := ""
		var oldestTime time.Time
		for key, entry := range c.entries {
			if oldestKey == "" || entry.LastSeen.Before(oldestTime) {
				oldestKey = key
				oldestTime = entry.LastSeen
			}
		}
		if oldestKey == "" {
			break
		}
		delete(c.entries, oldestKey)
	}

	return snapshot
}

// ── 快照构建 ────────────────────────────────────────────────────────────────

// buildLatencySnapshot 把 /party 与 /health 的数据合并成展示用快照（不读游戏内存，供测试与兜底使用）。
func buildLatencySnapshot(baseURL string, party latencyBridgeParty, health latencyBridgeHealth, localAccount string) LatencySnapshot {
	return buildLatencySnapshotWithMemory(baseURL, party, health, localAccount, latencyMemorySnapshot{})
}

// buildLatencySnapshotWithMemory 合并 /party、/health 与确定性游戏内存快照（LobbyPlayFab + SaveRoot + LocalProfile）。
func buildLatencySnapshotWithMemory(baseURL string, party latencyBridgeParty, health latencyBridgeHealth, localAccount string, mem latencyMemorySnapshot) LatencySnapshot {
	snapshot := LatencySnapshot{
		OK:              true,
		BridgeURL:       baseURL,
		BridgeReady:     party.PartyHooked || party.OK,
		InParty:         party.InNetwork && party.ConnectionState != "" && party.ConnectionState != "not_in_room",
		Region:          strings.TrimSpace(party.Region),
		RelayRTTMs:      party.RelayRTTMs,
		ConnectionState: strings.TrimSpace(party.ConnectionState),
		Players:         []LatencyPeer{},
		Members:         []LatencyMember{},
		UpdatedAt:       time.Now().Format("15:04:05"),
	}
	if snapshot.RelayRTTMs == 0 {
		snapshot.RelayRTTMs = -1
	}

	memByEntity := make(map[string]latencyMemLobbyMember, len(mem.LobbyMembers))
	memHostEntity := ""
	memBestJoinSeq := 0
	for _, mm := range mem.LobbyMembers {
		key := normalizeEntityID(mm.EntityID)
		if key == "" {
			continue
		}
		mm.EntityID = key
		memByEntity[key] = mm
		if mm.IsOwner {
			memHostEntity = key
		}
	}
	if memHostEntity == "" {
		for _, mm := range mem.LobbyMembers {
			key := normalizeEntityID(mm.EntityID)
			if key == "" || mm.JoinSeq <= 0 {
				continue
			}
			if memHostEntity == "" || mm.JoinSeq < memBestJoinSeq {
				memHostEntity = key
				memBestJoinSeq = mm.JoinSeq
			}
		}
	}

	members := orderedLatencyMembers(health)
	slotEntries := parseLobbySlotEntries(health)
	slots := make(map[int]string, len(slotEntries)+len(mem.LobbyMembers))
	for slot, entry := range slotEntries {
		slots[slot] = entry.Entity
	}
	// LobbyPlayFab 持有完整的 16 位实体ID，覆盖 id_container 71 字节截断碎片。
	for _, mm := range mem.LobbyMembers {
		if mm.Slot >= 0 && mm.EntityID != "" {
			slots[mm.Slot] = normalizeEntityID(mm.EntityID)
		}
	}

	leaderName := latencyPropValue(health.LobbyProbe.LobbyProps, "leader_name")
	leaderPlatform := ""
	if rawLeaderPlatform := latencyPropValue(health.LobbyProbe.LobbyProps, "leader_platform"); rawLeaderPlatform != "" {
		if leaderPlatformID, err := strconv.Atoi(rawLeaderPlatform); err == nil {
			leaderPlatform = latencyPlatformLabel(leaderPlatformID)
		}
	}
	snapshot.HostName = leaderName
	snapshot.HostPlatform = leaderPlatform

	// 汇总端点列表：先收 /party 已建立连接的端点，再把 LobbyPlayFab 里已在房间
	// 但 P2P 尚未握手完成的玩家以 connecting 状态立刻补入，避免非房主玩家迟迟不出现。
	type rawPeer struct {
		Local           bool
		EntityID        string
		UniqueID        uint32
		RTTMs           int
		ConnectionState string
		IsRelay         bool
		ConnectionType  string
	}
	rawPeers := make([]rawPeer, 0, len(party.Peers)+len(mem.LobbyMembers))
	seenEntities := make(map[string]bool, len(party.Peers)+len(mem.LobbyMembers))
	for _, peer := range party.Peers {
		rawPeers = append(rawPeers, rawPeer{
			Local:           peer.Local,
			EntityID:        peer.EntityID,
			UniqueID:        peer.UniqueID,
			RTTMs:           peer.RTTMs,
			ConnectionState: peer.ConnectionState,
			IsRelay:         peer.IsRelay,
			ConnectionType:  peer.ConnectionType,
		})
		if key := normalizeEntityID(peer.EntityID); key != "" {
			seenEntities[key] = true
		}
	}
	if snapshot.InParty || len(party.Peers) > 0 {
		for _, mm := range mem.LobbyMembers {
			key := normalizeEntityID(mm.EntityID)
			if key == "" || seenEntities[key] {
				continue
			}
			rawPeers = append(rawPeers, rawPeer{
				Local:           mm.IsLocal,
				EntityID:        key,
				UniqueID:        0,
				RTTMs:           -1,
				ConnectionState: "connecting",
			})
			seenEntities[key] = true
		}
	}

	// 房主判定，优先级从强到弱：
	//  1. 游戏内存 LobbyPlayFab 的 is_owner / 最小 join_seq；
	//  2. id_container 的入房顺序（第三段）最小；
	//  3. 拿不到序号时退回「Party 端点 unique_id 最小」，且只有 uid == 1 才敢用 leader_name。
	hostEntityKey := memHostEntity
	if hostEntityKey == "" {
		hostEntityKey = normalizeEntityID(latencyHostSlotEntity(slotEntries))
	}
	hostUniqueID := uint32(0)
	hasHostUID := false
	for _, peer := range rawPeers {
		if peer.UniqueID == 0 {
			continue
		}
		if !hasHostUID || peer.UniqueID < hostUniqueID {
			hostUniqueID = peer.UniqueID
			hasHostUID = true
		}
	}
	hostIsOriginal := hostEntityKey != "" || (hasHostUID && hostUniqueID == 1)
	isHostPeer := func(entityKey string, uniqueID uint32) bool {
		if hostEntityKey != "" {
			return entityKey == hostEntityKey
		}
		return hasHostUID && uniqueID == hostUniqueID
	}

	accountToMember := make(map[string]int, len(members))
	for index, member := range members {
		if member.Account != "" {
			accountToMember[member.Account] = index
		}
	}
	ownerMemberIndex := findLeaderMember(members, leaderName, leaderPlatform)
	memberUsed := make([]bool, len(members))

	players := make([]LatencyPeer, 0, len(rawPeers))
	memberOfPlayer := make([]int, 0, len(rawPeers))
	for _, peer := range rawPeers {
		entityKey := normalizeEntityID(peer.EntityID)
		_, account := splitPartyEntityID(peer.EntityID)
		mm, hasMem := memByEntity[entityKey]

		slot := peerSlot(slots, entityKey)
		if hasMem && mm.Slot >= 0 {
			slot = mm.Slot
		}

		player := LatencyPeer{
			RTTMs:       peer.RTTMs,
			Relay:       peer.IsRelay || strings.EqualFold(strings.TrimSpace(peer.ConnectionType), "relay"),
			State:       strings.ToLower(strings.TrimSpace(peer.ConnectionState)),
			EntityID:    peer.EntityID,
			UniqueID:    peer.UniqueID,
			Slot:        slot,
			AccountHint: strings.TrimSpace(account),
			Local: peer.Local || (hasMem && mm.IsLocal) || (strings.TrimSpace(party.LocalEntityID) != "" &&
				strings.EqualFold(entityKey, normalizeEntityID(party.LocalEntityID))),
			Leader: isHostPeer(entityKey, peer.UniqueID),
		}
		memberIndex := -1
		usedMem := false

		// 0) 确定性内存：LobbyPlayFab 成员信息（平台 / 平台账号 / 平台昵称）。
		if hasMem {
			if mm.Platform != "" {
				player.Platform = mm.Platform
			}
			if mm.PlatformAccount != "" {
				player.AccountHint = mm.PlatformAccount
				if index, ok := accountToMember[mm.PlatformAccount]; ok {
					memberIndex = index
				}
			}
			if mm.PlatformName != "" {
				player.PlatformName = mm.PlatformName
				usedMem = true
			}
		}

		// 1) 自己：Steam 活跃账号就是“我是谁”的确定答案。
		if player.Local && localAccount != "" {
			if index, ok := accountToMember[localAccount]; ok {
				if memberIndex < 0 {
					memberIndex = index
				}
				if player.Platform == "" {
					player.Platform = members[index].Platform
				}
				if player.PlatformName == "" {
					player.PlatformName = strings.TrimSpace(members[index].Name)
				}
				if player.InGameName == "" && strings.TrimSpace(members[index].InGame) != "" {
					player.InGameName = strings.TrimSpace(members[index].InGame)
				}
				if members[index].Account != "" {
					player.AccountHint = members[index].Account
				} else if player.AccountHint == "" {
					player.AccountHint = localAccount
				}
				if player.NameSource == "" {
					player.NameSource = "self"
				}
			}
		}

		// 2) 实体ID或账号提示严格匹配名册。
		if memberIndex < 0 {
			candidates := []string{entityKey, strings.TrimSpace(account), player.AccountHint}
			for _, candidate := range candidates {
				if candidate == "" {
					continue
				}
				if index, ok := accountToMember[candidate]; ok {
					memberIndex = index
					if player.Platform == "" {
						player.Platform = members[index].Platform
					}
					if player.PlatformName == "" {
						player.PlatformName = strings.TrimSpace(members[index].Name)
					}
					if player.InGameName == "" && strings.TrimSpace(members[index].InGame) != "" {
						player.InGameName = strings.TrimSpace(members[index].InGame)
					}
					if player.NameSource == "" {
						player.NameSource = "entity"
					}
					break
				}
			}
		}

		// 3) 房主：leader_name 与 leader_platform 来自大厅属性（跨平台房主的可靠来源）。
		if player.Leader && hostIsOriginal {
			if leaderName != "" && player.InGameName == "" {
				player.InGameName = leaderName
				if player.NameSource == "" {
					player.NameSource = "leader"
				}
			}
			if leaderPlatform != "" && player.Platform == "" {
				player.Platform = leaderPlatform
			}
			if ownerMemberIndex >= 0 && memberIndex < 0 {
				memberIndex = ownerMemberIndex
				if player.PlatformName == "" {
					player.PlatformName = strings.TrimSpace(members[ownerMemberIndex].Name)
				}
				if player.Platform == "" {
					player.Platform = members[ownerMemberIndex].Platform
				}
				if members[ownerMemberIndex].Account != "" {
					player.AccountHint = members[ownerMemberIndex].Account
				}
			}
		}

		// 4) 确定性内存：游戏内昵称（本机优先 LocalProfile，所有槽位查 SaveRoot / SBA）。
		if player.Local && strings.TrimSpace(mem.LocalInGameName) != "" {
			player.InGameName = strings.TrimSpace(mem.LocalInGameName)
			usedMem = true
		} else if player.Slot >= 0 {
			if ig := strings.TrimSpace(mem.SlotInGameNames[player.Slot]); ig != "" {
				player.InGameName = ig
				usedMem = true
			}
		}
		if player.Local && player.InGameName == "" && player.Slot >= 0 {
			if ig := strings.TrimSpace(mem.SlotInGameNames[player.Slot]); ig != "" {
				player.InGameName = ig
				usedMem = true
			}
		}

		player.Name = formatLatencyName(player.InGameName, player.PlatformName)
		if usedMem && player.Name != "" {
			player.NameSource = "memory"
		}

		if memberIndex >= 0 {
			memberUsed[memberIndex] = true
		}
		players = append(players, player)
		memberOfPlayer = append(memberOfPlayer, memberIndex)
	}

	// 5) 排除法：只剩一个没认出来的端点、名册里也只剩一个人时，配对才唯一。
	unresolved := make([]int, 0, len(players))
	for index := range players {
		if strings.TrimSpace(players[index].Name) == "" {
			unresolved = append(unresolved, index)
		}
	}
	remaining := make([]int, 0, len(members))
	for index := range members {
		if !memberUsed[index] {
			remaining = append(remaining, index)
		}
	}
	if len(unresolved) == 1 && len(remaining) == 1 {
		memberIndex := remaining[0]
		player := &players[unresolved[0]]
		if player.Platform == "" {
			player.Platform = members[memberIndex].Platform
		}
		if player.PlatformName == "" {
			player.PlatformName = strings.TrimSpace(members[memberIndex].Name)
		}
		if player.InGameName == "" && strings.TrimSpace(members[memberIndex].InGame) != "" {
			player.InGameName = strings.TrimSpace(members[memberIndex].InGame)
		}
		player.Name = formatLatencyName(player.InGameName, player.PlatformName)
		player.NameSource = "excluded"
		memberOfPlayer[unresolved[0]] = memberIndex
		memberUsed[memberIndex] = true
	}
	for index := range players {
		if strings.TrimSpace(players[index].Name) == "" {
			players[index].NameSource = "slot"
		}
	}

	// 名册反向补槽位与游戏内昵称。
	memberSlot := make([]int, len(members))
	memberInGame := make([]string, len(members))
	for index := range memberSlot {
		memberSlot[index] = -1
	}
	leaderMemberIndex := -1
	for index, memberIndex := range memberOfPlayer {
		if memberIndex < 0 {
			continue
		}
		if players[index].Slot >= 0 && memberSlot[memberIndex] < 0 {
			memberSlot[memberIndex] = players[index].Slot
		}
		if players[index].InGameName != "" && memberInGame[memberIndex] == "" {
			memberInGame[memberIndex] = players[index].InGameName
		}
		if players[index].Leader && leaderMemberIndex < 0 {
			leaderMemberIndex = memberIndex
		}
	}

	snapshot.Members = make([]LatencyMember, 0, len(members)+len(mem.LobbyMembers))
	seenMemberAccounts := make(map[string]bool, len(members))
	seenMemberNames := make(map[string]bool, len(members))
	for index, member := range members {
		inGame := memberInGame[index]
		if inGame == "" {
			inGame = member.InGame
		}
		if inGame == "" && index == leaderMemberIndex && leaderName != "" {
			inGame = leaderName
		}
		if member.Account != "" {
			seenMemberAccounts[member.Account] = true
		}
		if member.Name != "" {
			seenMemberNames[strings.ToLower(member.Name)] = true
		}
		snapshot.Members = append(snapshot.Members, LatencyMember{
			Platform:     member.Platform,
			Account:      member.Account,
			Name:         formatLatencyName(inGame, member.Name),
			InGameName:   inGame,
			PlatformName: member.Name,
			Slot:         memberSlot[index],
			Local:        localAccount != "" && member.Account == localAccount,
			Leader:       index == leaderMemberIndex,
		})
	}
	// 若 /health 尚未刷出 member_props，用 LobbyPlayFab 补齐名册展示。
	for _, mm := range mem.LobbyMembers {
		if mm.PlatformAccount != "" && seenMemberAccounts[mm.PlatformAccount] {
			continue
		}
		if mm.PlatformAccount == "" && mm.PlatformName != "" && seenMemberNames[strings.ToLower(mm.PlatformName)] {
			continue
		}
		inGame := ""
		if mm.IsLocal && mem.LocalInGameName != "" {
			inGame = mem.LocalInGameName
		} else if mm.Slot >= 0 {
			inGame = mem.SlotInGameNames[mm.Slot]
		}
		if inGame == "" && mm.IsOwner && leaderName != "" {
			inGame = leaderName
		}
		if mm.PlatformAccount != "" {
			seenMemberAccounts[mm.PlatformAccount] = true
		}
		if mm.PlatformName != "" {
			seenMemberNames[strings.ToLower(mm.PlatformName)] = true
		}
		snapshot.Members = append(snapshot.Members, LatencyMember{
			Platform:     mm.Platform,
			Account:      mm.PlatformAccount,
			Name:         formatLatencyName(inGame, mm.PlatformName),
			InGameName:   inGame,
			PlatformName: mm.PlatformName,
			Slot:         mm.Slot,
			Local:        mm.IsLocal || (localAccount != "" && mm.PlatformAccount == localAccount),
			Leader:       mm.IsOwner,
		})
	}

	knownSlots := map[int]struct{}{}
	for slot := range slots {
		if slot >= 0 {
			knownSlots[slot] = struct{}{}
		}
	}
	for _, player := range players {
		if player.Slot >= 0 {
			knownSlots[player.Slot] = struct{}{}
		}
		if player.Local && player.Leader {
			snapshot.LocalIsHost = true
		}
		if player.Leader {
			if snapshot.HostName == "" {
				if player.InGameName != "" {
					snapshot.HostName = player.InGameName
				} else if player.PlatformName != "" {
					snapshot.HostName = player.PlatformName
				}
			}
			if snapshot.HostPlatform == "" && player.Platform != "" {
				snapshot.HostPlatform = player.Platform
			}
		}
	}
	if !snapshot.LocalIsHost {
		for _, mm := range mem.LobbyMembers {
			if mm.IsLocal && mm.IsOwner {
				snapshot.LocalIsHost = true
				break
			}
		}
	}
	snapshot.SlotCount = len(knownSlots)
	snapshot.PlayerCount = len(players)

	sort.SliceStable(players, func(i, j int) bool {
		left, right := players[i], players[j]
		leftKnown, rightKnown := left.Slot >= 0, right.Slot >= 0
		if leftKnown != rightKnown {
			return leftKnown
		}
		if leftKnown && left.Slot != right.Slot {
			return left.Slot < right.Slot
		}
		if left.Leader != right.Leader {
			return left.Leader
		}
		return left.UniqueID < right.UniqueID
	})
	snapshot.Players = players
	return snapshot
}

// hasMissingLatencyPlatformName 检查快照中是否还有缺少平台昵称的端点（用于决定是否触发兜底堆扫描）。
func hasMissingLatencyPlatformName(snapshot LatencySnapshot) bool {
	for _, player := range snapshot.Players {
		if normalizeEntityID(player.EntityID) != "" && strings.TrimSpace(player.PlatformName) == "" {
			return true
		}
	}
	return false
}

// applyLatencyGameNames 仅对仍缺平台昵称的端点启用兜底堆扫描补名。
func applyLatencyGameNames(snapshot LatencySnapshot) LatencySnapshot {
	ids := make([]string, 0, len(snapshot.Players))
	for _, player := range snapshot.Players {
		if strings.TrimSpace(player.PlatformName) != "" {
			continue
		}
		if entity := normalizeEntityID(player.EntityID); entity != "" {
			ids = append(ids, entity)
		}
	}
	if len(ids) == 0 {
		return snapshot
	}
	return applyLatencyNames(snapshot, latencyGameNames(ids))
}

// applyLatencyNames 把「entityID → 平台昵称」贴到快照上（纯函数，方便回归测试）。
func applyLatencyNames(snapshot LatencySnapshot, names map[string]string) LatencySnapshot {
	if len(names) == 0 {
		return snapshot
	}
	for index := range snapshot.Players {
		player := &snapshot.Players[index]
		memoName := strings.TrimSpace(names[normalizeEntityID(player.EntityID)])
		if memoName == "" {
			continue
		}
		// 堆扫描拿到的是 PlayFab 平台昵称，只补 PlatformName，不动 InGameName。
		if strings.TrimSpace(player.PlatformName) != "" {
			continue
		}
		player.PlatformName = memoName
		player.Name = formatLatencyName(player.InGameName, player.PlatformName)
		switch {
		case player.Leader && strings.TrimSpace(player.InGameName) != "":
			player.NameSource = "leader+game"
		case player.NameSource == "" || player.NameSource == "slot":
			player.NameSource = "game"
		}
	}
	return snapshot
}

// selectLatencyPartySource 优先使用内置 patch_core.dll 共享内存，不可用时再尝试外部 HTTP 桥兜底。
func selectLatencyPartySource(
	fetchBuiltin func() (latencyBridgeParty, bool, string),
	fetchExternal func() (latencyBridgeParty, latencyBridgeHealth, bool),
) (party latencyBridgeParty, health latencyBridgeHealth, source string, errMsg string) {
	if fetchBuiltin != nil {
		if p, ok, msg := fetchBuiltin(); ok {
			return p, latencyBridgeHealth{}, "builtin", ""
		} else {
			errMsg = msg
		}
	}
	if fetchExternal != nil {
		if p, h, ok := fetchExternal(); ok {
			return p, h, "external", ""
		}
	}
	if errMsg == "" {
		errMsg = "未检测到游戏进程，请先启动游戏"
	}
	return latencyBridgeParty{}, latencyBridgeHealth{}, "", errMsg
}

// LatencySnapshot 拉取一次延迟数据（700ms 内复用缓存，避免前端轮询打爆桥）。
func (a *App) LatencySnapshot() LatencySnapshot {
	baseURL := a.latencyBridgeURL()
	customBridge := strings.TrimSpace(a.config.LatencyBridgeURL) != ""

	a.latencySnapMu.Lock()
	cached := a.latencySnapCache
	cachedAt := a.latencySnapAt
	a.latencySnapMu.Unlock()
	if !cachedAt.IsZero() && time.Since(cachedAt) < latencySnapshotCacheTTL {
		if cached.Source == "external" {
			cached.BridgeURL = baseURL
		}
		return cached
	}

	extTimeout := latencyBridgeFallbackTimout
	if customBridge {
		extTimeout = latencyBridgeTimeout
	}
	party, health, source, errMsg := selectLatencyPartySource(
		builtinLatencyParty.fetch,
		func() (latencyBridgeParty, latencyBridgeHealth, bool) {
			var p latencyBridgeParty
			if err := latencyHTTPGetJSONTimeout(baseURL+"/party", extTimeout, &p); err != nil {
				return latencyBridgeParty{}, latencyBridgeHealth{}, false
			}
			var h latencyBridgeHealth
			if err := latencyHTTPGetJSONTimeout(baseURL+"/health", extTimeout, &h); err != nil {
				h = latencyBridgeHealth{}
			}
			return p, h, true
		},
	)
	if source == "" {
		snapshot := LatencySnapshot{
			BridgeURL:  baseURL,
			RelayRTTMs: -1,
			Players:    []LatencyPeer{},
			Members:    []LatencyMember{},
			UpdatedAt:  time.Now().Format("15:04:05"),
			Error:      errMsg,
		}
		a.storeLatencySnapshot(snapshot)
		return snapshot
	}

	mem := readLatencyMemorySnapshot()
	now := time.Now()
	reportURL := ""
	if source == "external" {
		reportURL = baseURL
	}
	snapshot := buildLatencySnapshotWithMemory(reportURL, party, health, a.latencyLocalAccountID(), mem)
	snapshot.Source = source
	snapshot = latencyIdentities.applyAndRemember(snapshot, now)
	if hasMissingLatencyPlatformName(snapshot) {
		snapshot = applyLatencyGameNames(snapshot)
		snapshot = latencyIdentities.applyAndRemember(snapshot, now)
	}
	if !party.InNetwork || strings.TrimSpace(party.ConnectionState) == "not_in_room" {
		snapshot.Error = "未在联机房间中"
	}
	a.storeLatencySnapshot(snapshot)
	return snapshot
}

func (a *App) storeLatencySnapshot(snapshot LatencySnapshot) {
	a.latencySnapMu.Lock()
	a.latencySnapCache = snapshot
	a.latencySnapAt = time.Now()
	a.latencySnapMu.Unlock()
}

func (a *App) invalidateLatencySnapshotCache() {
	a.latencySnapMu.Lock()
	a.latencySnapAt = time.Time{}
	a.latencySnapMu.Unlock()
}

// validateLatencyKickRequest 校验踢出请求的权限与目标合法性（纯函数，供单测覆盖）。
func validateLatencyKickRequest(
	snapshot LatencySnapshot,
	mem latencyMemorySnapshot,
	entityID string,
	slot int,
	uniqueID uint32,
) (resolvedEntity string, resolvedSlot int, resolvedUID uint32, err error) {
	if !snapshot.OK || !snapshot.InParty {
		return "", -1, 0, fmt.Errorf("当前未在联机房间中，无法踢出玩家")
	}

	// 优先以游戏内存 LobbyPlayFab 的本机成员 IsOwner 为准，未读到时回退到快照的 LocalIsHost。
	hasMemLocal := false
	memLocalOwner := false
	for _, mm := range mem.LobbyMembers {
		if mm.IsLocal {
			hasMemLocal = true
			if mm.IsOwner {
				memLocalOwner = true
			}
		}
	}
	isHost := snapshot.LocalIsHost
	if hasMemLocal {
		isHost = memLocalOwner
	}
	if !isHost {
		return "", -1, 0, fmt.Errorf("仅房主可以踢出玩家")
	}

	wantEntity := normalizeEntityID(entityID)
	if wantEntity == "" && uniqueID == 0 {
		return "", -1, 0, fmt.Errorf("缺少目标玩家标识")
	}

	var matched *LatencyPeer
	for idx := range snapshot.Players {
		p := &snapshot.Players[idx]
		if wantEntity != "" && normalizeEntityID(p.EntityID) == wantEntity {
			matched = p
			break
		}
		if wantEntity == "" && uniqueID != 0 && p.UniqueID == uniqueID {
			matched = p
			break
		}
	}
	if matched == nil {
		return "", -1, 0, fmt.Errorf("未在当前房间中找到该玩家（可能已离房）")
	}
	if matched.Local {
		return "", -1, 0, fmt.Errorf("不能踢出自己")
	}
	if matched.Leader {
		return "", -1, 0, fmt.Errorf("不能踢出房主")
	}

	resolvedEntity = strings.TrimSpace(matched.EntityID)
	if resolvedEntity == "" {
		resolvedEntity = strings.TrimSpace(entityID)
	}
	normTarget := normalizeEntityID(resolvedEntity)
	for _, mm := range mem.LobbyMembers {
		if normTarget != "" && normalizeEntityID(mm.EntityID) == normTarget {
			if mm.IsLocal {
				return "", -1, 0, fmt.Errorf("不能踢出自己")
			}
			if mm.IsOwner {
				return "", -1, 0, fmt.Errorf("不能踢出房主")
			}
		}
	}

	resolvedSlot = matched.Slot
	if resolvedSlot < 0 && slot >= 0 {
		resolvedSlot = slot
	}
	resolvedUID = matched.UniqueID
	if resolvedUID == 0 {
		resolvedUID = uniqueID
	}
	return resolvedEntity, resolvedSlot, resolvedUID, nil
}

// LatencyKickPlayer 由房主在大厅或对局内定向踢出指定队友。
func (a *App) LatencyKickPlayer(entityID string, slot int, uniqueID uint32) error {
	a.invalidateLatencySnapshotCache()
	snapshot := a.LatencySnapshot()
	mem := readLatencyMemorySnapshot()

	resolvedEntity, resolvedSlot, resolvedUID, err := validateLatencyKickRequest(snapshot, mem, entityID, slot, uniqueID)
	if err != nil {
		return err
	}
	if err := builtinLatencyParty.kickPeer(resolvedEntity, resolvedSlot, resolvedUID); err != nil {
		return err
	}
	a.invalidateLatencySnapshotCache()
	return nil
}

// ── 调试信息 ────────────────────────────────────────────────────────────────

// LatencyPropDebug 是给页面“名称解析诊断”用的原始成员属性条目。
type LatencyPropDebug struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// LatencyPeerDebug 返回 /party 的原始端点信息，用来核对端点与槽位的对应关系。
type LatencyPeerDebug struct {
	EntityID     string `json:"entityId"`
	UniqueID     uint32 `json:"uniqueId"`
	RTTMs        int    `json:"rttMs"`
	Local        bool   `json:"local"`
	Leader       bool   `json:"leader"`
	Name         string `json:"name"`
	InGameName   string `json:"inGameName,omitempty"`
	PlatformName string `json:"platformName,omitempty"`
	Source       string `json:"source"`
	Slot         int    `json:"slot"`
}

// LatencyPeerDebugList 拉一次快照并给出每个端点的解析结果。
func (a *App) LatencyPeerDebugList() []LatencyPeerDebug {
	snapshot := a.LatencySnapshot()
	result := make([]LatencyPeerDebug, 0, len(snapshot.Players))
	for _, player := range snapshot.Players {
		result = append(result, LatencyPeerDebug{
			EntityID:     player.EntityID,
			UniqueID:     player.UniqueID,
			RTTMs:        player.RTTMs,
			Local:        player.Local,
			Leader:       player.Leader,
			Name:         player.Name,
			InGameName:   player.InGameName,
			PlatformName: player.PlatformName,
			Source:       player.NameSource,
			Slot:         player.Slot,
		})
	}
	return result
}

// LatencySlotDebug 返回 id_container 原文与解析出的 槽位→实体ID，用于核对映射。
type LatencySlotDebug struct {
	Raw  string            `json:"raw"`
	Slot map[string]string `json:"slot"`
}

// LatencySlotDebugInfo 读取一次 /health 给出槽位映射信息。
func (a *App) LatencySlotDebugInfo() LatencySlotDebug {
	info := LatencySlotDebug{Slot: map[string]string{}}
	var health latencyBridgeHealth
	if err := latencyHTTPGetJSON(a.latencyBridgeURL()+"/health", &health); err != nil {
		return info
	}
	info.Raw = latencyPropValue(health.LobbyProbe.LobbyProps, "id_container")
	for slot, entity := range parseLobbySlotEntityIDs(health) {
		info.Slot[strconv.Itoa(slot)] = entity
	}
	return info
}

// LatencyMemberDebug 返回插件探针里记录的全部成员属性（用于确认名称来源）。
func (a *App) LatencyMemberDebug() []LatencyPropDebug {
	var health latencyBridgeHealth
	if err := latencyHTTPGetJSON(a.latencyBridgeURL()+"/health", &health); err != nil {
		return nil
	}
	props := make([]LatencyPropDebug, 0, len(health.LobbyProbe.MemberProps))
	for _, prop := range health.LobbyProbe.MemberProps {
		if strings.Contains(prop.K, "@") {
			props = append(props, LatencyPropDebug{Key: prop.K, Value: prop.V, Count: prop.N})
		}
	}
	sort.SliceStable(props, func(i, j int) bool { return props[i].Key < props[j].Key })
	return props
}

// ── 悬浮窗 ──

// ensureOverlay 创建悬浮窗并恢复上次保存的位置/大小。
func (a *App) ensureOverlay() *latencyOverlayWindow {
	if a.latencyOverlay != nil {
		return a.latencyOverlay
	}
	a.latencyOverlay = newLatencyOverlayWindow()
	a.latencyOverlay.onPlacement = a.persistLatencyOverlayPlacement
	if err := a.loadConfig(); err == nil {
		a.latencyOverlay.applySaved(a.config.LatencyOverlay)
	}
	return a.latencyOverlay
}

// LatencyOverlaySetEnabled 打开/关闭延迟悬浮窗（可拖动、可缩放大小、位置会保存）。
func (a *App) LatencyOverlaySetEnabled(enabled bool) error {
	overlay := a.ensureOverlay()
	if !enabled {
		a.stopLatencyOverlayLoop()
		overlay.stop()
		return nil
	}
	if err := overlay.start(); err != nil {
		return err
	}
	a.startLatencyOverlayLoop()
	return nil
}

// LatencyOverlaySetScale 设置悬浮窗字号缩放（80% ~ 250%）。
func (a *App) LatencyOverlaySetScale(percent int) error {
	a.ensureOverlay().setScale(percent)
	return nil
}

// LatencyOverlaySetOpacity 设置悬浮窗背景不透明度（0% ~ 100%）。
func (a *App) LatencyOverlaySetOpacity(percent int) error {
	a.ensureOverlay().setOpacity(percent)
	return nil
}

// LatencyOverlaySetTextOpacity 设置悬浮窗文字不透明度（10% ~ 100%），与背景独立。
func (a *App) LatencyOverlaySetTextOpacity(percent int) error {
	a.ensureOverlay().setTextOpacity(percent)
	return nil
}

// LatencyOverlayResetPosition 把悬浮窗移回鼠标所在显示器的右上角（拖丢了就靠它找回来）。
func (a *App) LatencyOverlayResetPosition() error {
	a.ensureOverlay().resetPosition()
	return nil
}

// latencyOverlaySettings 是落盘的悬浮窗位置/大小（不透明度与缩放走页面 localStorage）。
type latencyOverlaySettings struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// persistLatencyOverlayPlacement 在拖动/缩放结束后保存位置。
func (a *App) persistLatencyOverlayPlacement(x, y, width, height int) {
	if err := a.loadConfig(); err != nil {
		return
	}
	a.config.LatencyOverlay = latencyOverlaySettings{X: x, Y: y, W: width, H: height}
	_ = a.saveConfig()
}

func (a *App) startLatencyOverlayLoop() {
	a.latencyLoopMu.Lock()
	defer a.latencyLoopMu.Unlock()
	if a.latencyLoopStop != nil {
		return
	}
	stop := make(chan struct{})
	a.latencyLoopStop = stop
	go func() {
		// 立刻推一次，避免悬浮窗开启后 1 秒内是空的。
		if a.latencyOverlay != nil {
			a.latencyOverlay.setSnapshot(a.LatencySnapshot())
		}
		ticker := time.NewTicker(latencyOverlayInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				snapshot := a.LatencySnapshot()
				if a.latencyOverlay != nil {
					a.latencyOverlay.setSnapshot(snapshot)
				}
			}
		}
	}()
}

func (a *App) stopLatencyOverlayLoop() {
	a.latencyLoopMu.Lock()
	defer a.latencyLoopMu.Unlock()
	if a.latencyLoopStop == nil {
		return
	}
	close(a.latencyLoopStop)
	a.latencyLoopStop = nil
}
