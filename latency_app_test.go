//go:build windows

package main

import (
	"encoding/binary"
	"testing"
	"time"
)

// latencyTestHealth 用一次真实房间的 /health 快照做回归样本：
//
//	id_container 被插件截断在 71 字节（最后一个槽位只剩实体ID前缀 "F763"），
//	成员属性里 Chiyo 被两个句柄读到（房主会被 PFLobbyGetOwner 和成员列表各读一次）。
func latencyTestHealth() latencyBridgeHealth {
	var health latencyBridgeHealth
	health.LobbyProbe.LobbyProps = []latencyBridgeProp{
		{K: "id_container", V: "6 0:86F865409655059B:1 1:DABA2FB37C18FFB9:5 2:7BF77D09A415A364:3 3:F763"},
		{K: "leader_name", V: "Nex"},
		{K: "leader_platform", V: "3"},
	}
	health.LobbyProbe.MemberProps = []latencyBridgeProp{
		{K: "member_platform@906ef0", V: "Steam"},
		{K: "member_platform_account_id@906ef0", V: "76561198342474722"},
		{K: "member_platform_user_name@906ef0", V: "Chiyo"},
		{K: "member_platform@561218", V: "PlayStation5"},
		{K: "member_platform_account_id@561218", V: "6523567496935917240"},
		{K: "member_platform_user_name@561218", V: "a67spartanman"},
		{K: "member_platform@561238", V: "Steam"},
		{K: "member_platform_account_id@561238", V: "76561199079353705"},
		{K: "member_platform_user_name@561238", V: "苦瓜"},
		{K: "member_platform@561258", V: "PlayStation5"},
		{K: "member_platform_account_id@561258", V: "2645272095037693807"},
		{K: "member_platform_user_name@561258", V: "Noire_CPU_115"},
		{K: "member_platform@561278", V: "Steam"},
		{K: "member_platform_account_id@561278", V: "76561198342474722"},
		{K: "member_platform_user_name@561278", V: "Chiyo"},
	}
	return health
}

func latencyTestParty() latencyBridgeParty {
	var party latencyBridgeParty
	party.OK = true
	party.PartyHooked = true
	party.InNetwork = true
	party.ConnectionState = "connected"
	party.Region = "WestEurope"
	party.RelayRTTMs = 295
	party.LocalEntityID = "F7636E318D366FF4"
	party.Peers = []latencyBridgePeer{
		{Local: true, EntityID: "F7636E318D366FF4", UniqueID: 4, RTTMs: -1, ConnectionState: "connected", IsRelay: true, ConnectionType: "relay"},
		{EntityID: "86F865409655059B", UniqueID: 1, RTTMs: 176, ConnectionState: "connected", ConnectionType: "direct"},
		{EntityID: "DABA2FB37C18FFB9", UniqueID: 2, RTTMs: 529, ConnectionState: "connected", IsRelay: true, ConnectionType: "relay"},
		{EntityID: "7BF77D09A415A364", UniqueID: 3, RTTMs: 255, ConnectionState: "connected", ConnectionType: "direct"},
	}
	return party
}

const latencyTestLocalAccount = "76561199079353705" // 本机 Steam 活跃账号（苦瓜）

func TestParseLobbySlotEntityIDsHandlesTruncation(t *testing.T) {
	slots := parseLobbySlotEntityIDs(latencyTestHealth())
	if len(slots) != 4 {
		t.Fatalf("expected 4 slots, got %d (%v)", len(slots), slots)
	}
	if slots[0] != "86F865409655059B" || slots[1] != "DABA2FB37C18FFB9" || slots[2] != "7BF77D09A415A364" {
		t.Fatalf("unexpected slots: %v", slots)
	}
	// 最后一项被截断成前缀，必须原样保留并仍能匹配。
	if slots[3] != "F763" {
		t.Fatalf("expected truncated slot 3 fragment, got %q", slots[3])
	}
}

func TestLatencySlotEntityMatches(t *testing.T) {
	cases := []struct {
		slotEntity string
		peerEntity string
		want       bool
	}{
		{"F763", "F7636E318D366FF4", true},
		{"868", "86805C05C3A5458C", true}, // 插件把 id_container 截断到 71 字节，最后一项常剩 3 位
		{"F7636E318D366FF4", "F7636E318D366FF4", true},
		{"f7636e318d366ff4", "F7636E318D366FF4", true},
		{"F7", "F7636E318D366FF4", false}, // 太短，不参与前缀匹配
		{"DABA2FB37C18FFB9", "F7636E318D366FF4", false},
		{"", "F7636E318D366FF4", false},
	}
	for _, tc := range cases {
		if got := latencySlotEntityMatches(tc.slotEntity, tc.peerEntity); got != tc.want {
			t.Fatalf("latencySlotEntityMatches(%q,%q) = %v, want %v", tc.slotEntity, tc.peerEntity, got, tc.want)
		}
	}
}

func TestPeerSlotAndTruncatedFragment(t *testing.T) {
	slots := parseLobbySlotEntityIDs(latencyTestHealth())
	if slot := peerSlot(slots, "F7636E318D366FF4"); slot != 3 {
		t.Fatalf("local entity should map to slot 3, got %d", slot)
	}
	if slot := peerSlot(slots, "86F865409655059B"); slot != 0 {
		t.Fatalf("host entity should map to slot 0, got %d", slot)
	}
	if slot := peerSlot(slots, "UNKNOWNENTITY"); slot != -1 {
		t.Fatalf("unknown entity should map to -1, got %d", slot)
	}
}

func TestOrderedLatencyMembersCountsHandles(t *testing.T) {
	members := orderedLatencyMembers(latencyTestHealth())
	if len(members) != 4 {
		t.Fatalf("expected 4 deduped members, got %d (%+v)", len(members), members)
	}
	var ownerCount int
	for _, member := range members {
		if member.Handles >= 2 {
			ownerCount++
			if member.Account != "76561198342474722" {
				t.Fatalf("duplicated handle should be the repeated account, got %+v", member)
			}
		}
	}
	// Handles 只是诊断信息（同一账号被几个句柄读到），不再用于判定房主。
	if ownerCount != 1 {
		t.Fatalf("expected exactly one duplicated account, got %d", ownerCount)
	}
}

func TestFindLeaderMemberRequiresNameAndPlatform(t *testing.T) {
	members := orderedLatencyMembers(latencyTestHealth())

	// 名册里没有 Nex → 不能认任何人当房主。
	if index := findLeaderMember(members, "Nex", "PS5"); index != -1 {
		t.Fatalf("no member should match leader name Nex, got index %d", index)
	}
	// 名字对上但平台不对 → 也不能认。
	if index := findLeaderMember(members, "Chiyo", "PS5"); index != -1 {
		t.Fatalf("platform mismatch must not match, got index %d", index)
	}
	// 名字 + 平台都对上 → 才认。
	index := findLeaderMember(members, "Chiyo", "Steam")
	if index < 0 || members[index].Account != "76561198342474722" {
		t.Fatalf("Chiyo on Steam should be found, got index %d", index)
	}
	// 平台未知时只比名字。
	if index := findLeaderMember(members, "苦瓜", ""); index < 0 || members[index].Name != "苦瓜" {
		t.Fatalf("leader lookup without platform info should match by name, got %d", index)
	}

	// Switch 2 与 Windows（enum=0）必须参与精确平台匹配，不能把 0 当成“未知平台”。
	crossMembers := []latencyMemberName{
		{Platform: "Steam", Account: "1001", Name: "Rin"},
		{Platform: "Switch2", Account: "2002", Name: "Rin"},
		{Platform: "Windows", Account: "3003", Name: "Rin"},
	}
	if index := findLeaderMember(crossMembers, "Rin", "Switch 2"); index != 1 {
		t.Fatalf("Switch 2 leader should match Switch2 member (idx 1), got %d", index)
	}
	if index := findLeaderMember(crossMembers, "Rin", "Windows"); index != 2 {
		t.Fatalf("Windows leader (enum=0) should match Windows member (idx 2), got %d", index)
	}
	if index := findLeaderMember(crossMembers[:2], "Rin", "Windows"); index != -1 {
		t.Fatalf("Windows leader must not match Steam/Switch2 members, got %d", index)
	}
	if index := findLeaderMember(crossMembers[:1], "Rin", "Switch 2"); index != -1 {
		t.Fatalf("Switch 2 leader must not match Steam member, got %d", index)
	}
}

func TestLatencyPlatformEnumMapping(t *testing.T) {
	labelCases := []struct {
		id   int
		want string
	}{
		{0, "Windows"},
		{1, "Steam"},
		{2, "PS4"},
		{3, "PS5"},
		{4, ""},
		{5, "Switch 2"},
		{-1, ""},
		{99, ""},
	}
	for _, tc := range labelCases {
		if got := latencyPlatformLabel(tc.id); got != tc.want {
			t.Fatalf("latencyPlatformLabel(%d) = %q, want %q", tc.id, got, tc.want)
		}
	}

	idCases := []struct {
		label string
		want  int
	}{
		{"Windows", 0},
		{"  windows ", 0},
		{"Steam", 1},
		{"PlayStation4", 2},
		{"PS4", 2},
		{"PlayStation5", 3},
		{"ps5", 3},
		{"Switch2", 5},
		{"Switch 2", 5},
		{"ns2", 5},
		{"", -1},
		{"Xbox", -1},
		{"XboxOne", -1},
		{"XboxSeries", -1},
		{"unknown", -1},
	}
	for _, tc := range idCases {
		if got := latencyPlatformID(tc.label); got != tc.want {
			t.Fatalf("latencyPlatformID(%q) = %d, want %d", tc.label, got, tc.want)
		}
	}
}

func TestBuildLatencySnapshotLeaderPlatformEdgeCases(t *testing.T) {
	makeSnap := func(rawPlatform string, includeProp bool) LatencySnapshot {
		health := latencyJoinSeqHealth()
		props := []latencyBridgeProp{
			{K: "id_container", V: "10 0:28CB44AEE8F22D24:1 1:F7636E318D366FF4:8"},
			{K: "leader_name", V: "HostA"},
		}
		if includeProp {
			props = append(props, latencyBridgeProp{K: "leader_platform", V: rawPlatform})
		}
		health.LobbyProbe.LobbyProps = props
		return buildLatencySnapshot("http://127.0.0.1:28810", latencyJoinSeqParty(), health, latencyTestLocalAccount)
	}

	cases := []struct {
		name        string
		raw         string
		includeProp bool
		want        string
	}{
		{"missing leader_platform stays empty", "", false, ""},
		{"empty leader_platform stays empty", "", true, ""},
		{"whitespace leader_platform stays empty", "   ", true, ""},
		{"non-numeric leader_platform stays empty", "invalid", true, ""},
		{"minus one stays empty", "-1", true, ""},
		{"reserved 4 stays empty", "4", true, ""},
		{"0 resolves to Windows", "0", true, "Windows"},
		{"5 resolves to Switch 2", "5", true, "Switch 2"},
	}
	for _, tc := range cases {
		snap := makeSnap(tc.raw, tc.includeProp)
		if snap.HostPlatform != tc.want {
			t.Fatalf("%s: HostPlatform = %q, want %q", tc.name, snap.HostPlatform, tc.want)
		}
		var host LatencyPeer
		for _, p := range snap.Players {
			if p.Leader {
				host = p
				break
			}
		}
		if host.Platform != tc.want {
			t.Fatalf("%s: host peer Platform = %q, want %q", tc.name, host.Platform, tc.want)
		}
	}
}

func TestBuildLatencySnapshotMarksHostWhenLeaderNameMatches(t *testing.T) {
	var health = latencyTestHealth()
	// 房主真实在名册里（Steam，昵称 Chiyo）时，应该被标成房主并拿到槽位。
	health.LobbyProbe.LobbyProps = []latencyBridgeProp{
		{K: "id_container", V: "6 0:86F865409655059B:1 1:DABA2FB37C18FFB9:5 2:7BF77D09A415A364:3 3:F763"},
		{K: "leader_name", V: "Chiyo"},
		{K: "leader_platform", V: "1"},
	}
	snapshot := buildLatencySnapshot("http://127.0.0.1:28810", latencyTestParty(), health, latencyTestLocalAccount)
	var host LatencyPeer
	for _, player := range snapshot.Players {
		if player.Leader {
			host = player
		}
	}
	if host.Name != "Chiyo（Chiyo）" || host.InGameName != "Chiyo" || host.PlatformName != "Chiyo" || host.Platform != "Steam" || host.Slot != 0 {
		t.Fatalf("host row mismatch: %+v", host)
	}
	var marked int
	for _, member := range snapshot.Members {
		if !member.Leader {
			continue
		}
		marked++
		if member.Account != "76561198342474722" || member.Slot != 0 {
			t.Fatalf("roster host entry mismatch: %+v", member)
		}
	}
	if marked != 1 {
		t.Fatalf("exactly one roster member should be marked as host, got %d", marked)
	}
}

func TestBuildLatencySnapshotUsesDeterministicNamesOnly(t *testing.T) {
	snapshot := buildLatencySnapshot("http://127.0.0.1:28810", latencyTestParty(), latencyTestHealth(), latencyTestLocalAccount)
	if !snapshot.OK || !snapshot.InParty {
		t.Fatalf("snapshot should be ok/in party: %+v", snapshot)
	}
	if snapshot.HostName != "Nex" {
		t.Fatalf("host name should come from leader_name, got %q", snapshot.HostName)
	}
	if len(snapshot.Players) != 4 {
		t.Fatalf("expected 4 players, got %d", len(snapshot.Players))
	}

	bySlot := map[int]LatencyPeer{}
	for _, player := range snapshot.Players {
		bySlot[player.Slot] = player
	}

	host, ok := bySlot[0]
	if !ok || !host.Leader || host.Name != "Nex" {
		t.Fatalf("slot 0 should be the host named Nex (leader_name only), got %+v", host)
	}
	// 房主是非 Steam 平台时，平台只能取 lobby_props.leader_platform（3 = PS5）。
	if host.Platform != "PS5" {
		t.Fatalf("host platform should come from leader_platform (PS5), got %q", host.Platform)
	}
	if snapshot.HostPlatform != "PS5" {
		t.Fatalf("snapshot.HostPlatform should be PS5, got %q", snapshot.HostPlatform)
	}
	// 名册里没有叫 Nex 的成员（房主可能已换人/属性残留），不能把别人标成房主。
	for _, member := range snapshot.Members {
		if member.Leader {
			t.Fatalf("no roster member matches leader_name Nex, none should be marked host: %+v", member)
		}
	}
	if host.NameSource != "leader" {
		t.Fatalf("host name source should be leader, got %q", host.NameSource)
	}

	self, ok := bySlot[3]
	if !ok || !self.Local || self.Name != "苦瓜" || self.NameSource != "self" {
		t.Fatalf("slot 3 should be the local player 苦瓜, got %+v", self)
	}

	// 关键回归：槽位 1/2 的身份无法从大厅属性确定，绝不能再“按顺序”贴名字。
	for _, slot := range []int{1, 2} {
		player, ok := bySlot[slot]
		if !ok {
			t.Fatalf("slot %d missing", slot)
		}
		if player.Name != "" {
			t.Fatalf("slot %d must not be named by guesswork, got %q (source=%s)", slot, player.Name, player.NameSource)
		}
		if player.NameSource != "slot" {
			t.Fatalf("slot %d source should be slot, got %q", slot, player.NameSource)
		}
	}
}

func TestBuildLatencySnapshotExclusionWhenSingleCandidate(t *testing.T) {
	party := latencyTestParty()
	// 只留房主和一个陌生端点：陌生端点在名册里只剩一个候选 → 排除法可以确定。
	party.Peers = []latencyBridgePeer{
		{EntityID: "86F865409655059B", UniqueID: 1, RTTMs: 176, ConnectionState: "connected", ConnectionType: "direct"},
		{Local: true, EntityID: "F7636E318D366FF4", UniqueID: 4, RTTMs: -1, ConnectionState: "connected", IsRelay: true, ConnectionType: "relay"},
	}

	var health latencyBridgeHealth
	health.LobbyProbe.LobbyProps = []latencyBridgeProp{
		{K: "id_container", V: "2 0:86F865409655059B:1 1:F7636E318D366FF4:2"},
		{K: "leader_name", V: "Nex"},
	}
	health.LobbyProbe.MemberProps = []latencyBridgeProp{
		{K: "member_platform@aaa", V: "Steam"},
		{K: "member_platform_account_id@aaa", V: "76561198342474722"},
		{K: "member_platform_user_name@aaa", V: "Chiyo"},
		{K: "member_platform@bbb", V: "Steam"},
		{K: "member_platform_account_id@bbb", V: "76561199079353705"},
		{K: "member_platform_user_name@bbb", V: "苦瓜"},
		{K: "member_platform@ccc", V: "Steam"},
		{K: "member_platform_account_id@ccc", V: "76561198342474722"},
		{K: "member_platform_user_name@ccc", V: "Chiyo"},
	}

	snapshot := buildLatencySnapshot("http://127.0.0.1:28810", party, health, latencyTestLocalAccount)
	if len(snapshot.Players) != 2 {
		t.Fatalf("expected 2 players, got %d", len(snapshot.Players))
	}
	for _, player := range snapshot.Players {
		if player.Slot == 1 && player.Local {
			if player.Name != "苦瓜" {
				t.Fatalf("local player name mismatch: %+v", player)
			}
		}
		if player.Slot == 0 {
			if player.NameSource != "leader" {
				t.Fatalf("host should resolve via leader_name, got %+v", player)
			}
		}
	}
}

func TestFormatLatencyName(t *testing.T) {
	cases := []struct {
		inGame   string
		platform string
		want     string
	}{
		{"老八", "苦瓜", "老八（苦瓜）"},
		{"苦瓜", "苦瓜", "苦瓜（苦瓜）"},
		{"", "苦瓜", "苦瓜"},
		{"老八", "", "老八"},
		{"  老八 ", " 苦瓜 ", "老八（苦瓜）"},
	}
	for _, tc := range cases {
		if got := formatLatencyName(tc.inGame, tc.platform); got != tc.want {
			t.Fatalf("formatLatencyName(%q,%q) = %q, want %q", tc.inGame, tc.platform, got, tc.want)
		}
	}
}

func TestSplitPartyEntityID(t *testing.T) {
	cases := []struct {
		input        string
		wantPlatform string
		wantAccount  string
	}{
		{"Steam:76561199079353705", "Steam", "76561199079353705"},
		{"PSN:8008609534619135078", "PSN", "8008609534619135078"},
		{"", "", ""},
		{"76561199079353705", "", "76561199079353705"},
	}
	for _, tc := range cases {
		platform, account := splitPartyEntityID(tc.input)
		if platform != tc.wantPlatform || account != tc.wantAccount {
			t.Fatalf("splitPartyEntityID(%q) = (%q,%q), want (%q,%q)", tc.input, platform, account, tc.wantPlatform, tc.wantAccount)
		}
	}
}

func TestNormalizeEntityID(t *testing.T) {
	cases := map[string]string{
		"F7636E318D366FF4":                      "F7636E318D366FF4",
		"f7636e318d366ff4":                      "F7636E318D366FF4",
		"title_player_account:B0C00E65D232A7D4": "B0C00E65D232A7D4",
		"Steam:76561199079353705":               "76561199079353705",
		"  F7636E318D366FF4  ":                  "F7636E318D366FF4",
	}
	for input, want := range cases {
		if got := normalizeEntityID(input); got != want {
			t.Fatalf("normalizeEntityID(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLatencyOverlayMetricsScale(t *testing.T) {
	_, titleSize, rowHeight, pad := latencyOverlayMetrics(200)
	_, baseTitle, baseRow, basePad := latencyOverlayMetrics(100)
	if titleSize != baseTitle*2 || rowHeight != baseRow*2 || pad != basePad*2 {
		t.Fatalf("scale 200%% should double metrics, got title=%d row=%d pad=%d", titleSize, rowHeight, pad)
	}
}

func TestLatencyOverlayLayoutColumnsDoNotOverlap(t *testing.T) {
	rows := []latencyOverlayRow{
		{Slot: 0, Name: "Nex（Chiyo）", Tag: "房主", RTT: 176, Relay: false, Leader: true},
		{Slot: 1, Name: "未识别", Tag: "", RTT: 529, Relay: true},
		{Slot: 3, Name: "苦瓜", Tag: "我", RTT: -1, Relay: true, Local: true},
	}
	for _, scale := range []int{80, 100, 150, 250} {
		metrics := latencyColumnMetrics{
			slotWidth:  24 * scale / 100,
			nameWidth:  90 * scale / 100,
			tagWidth:   40 * scale / 100,
			rttWidth:   46 * scale / 100,
			routeWidth: 32 * scale / 100,
		}
		ideal := latencyOverlayIdealWidth(metrics, scale)
		layout := computeLatencyOverlayLayout(ideal, len(rows), scale, metrics)
		if layout.slotX1 > layout.nameX0 || layout.nameX1 > layout.tagX0 ||
			layout.tagX1 > layout.rttX0 || layout.rttX1 > layout.routeX0 {
			t.Fatalf("scale %d: columns overlap: slot=%d-%d name=%d-%d tag=%d-%d rtt=%d-%d route=%d-%d",
				scale, layout.slotX0, layout.slotX1, layout.nameX0, layout.nameX1,
				layout.tagX0, layout.tagX1, layout.rttX0, layout.rttX1, layout.routeX0, layout.routeX1)
		}
		if layout.routeX1 > ideal-layout.pad+1 {
			t.Fatalf("scale %d: route column overflows ideal width (%d > %d)", scale, layout.routeX1, ideal-layout.pad)
		}
		if layout.contentHeight() <= 0 {
			t.Fatalf("scale %d: content height must be positive", scale)
		}
	}
}

// latencyJoinSeqHealth 复刻真实房间：id_container 的第三段是入房顺序，
// 房主（與妳相戀到生命盡頭 / 平台昵称 GG?）在槽位 0、序号 1，
// 但它的 Party 端点 unique_id 是 4，而不是最小那个 —— 旧逻辑就是这样把
// leader_name 挂到了 uid=1 的玩家身上。
func latencyJoinSeqHealth() latencyBridgeHealth {
	var health latencyBridgeHealth
	health.LobbyProbe.LobbyProps = []latencyBridgeProp{
		{K: "id_container", V: "10 0:28CB44AEE8F22D24:1 1:F7636E318D366FF4:8 2:8444E4F8E71E0C90:9 3:868"},
		{K: "leader_name", V: "與妳相戀到生命盡頭"},
		{K: "leader_platform", V: "5"},
	}
	health.LobbyProbe.MemberProps = []latencyBridgeProp{
		{K: "member_platform@a7b8c8", V: "Steam"},
		{K: "member_platform_account_id@a7b8c8", V: "76561199079353705"},
		{K: "member_platform_user_name@a7b8c8", V: "苦瓜"},
	}
	return health
}

func latencyJoinSeqParty() latencyBridgeParty {
	var party latencyBridgeParty
	party.OK = true
	party.PartyHooked = true
	party.InNetwork = true
	party.ConnectionState = "connected"
	party.LocalEntityID = "F7636E318D366FF4"
	party.Peers = []latencyBridgePeer{
		{Local: true, EntityID: "F7636E318D366FF4", UniqueID: 3, RTTMs: -1, ConnectionState: "connected", IsRelay: true, ConnectionType: "relay"},
		{EntityID: "28CB44AEE8F22D24", UniqueID: 4, RTTMs: 362, ConnectionState: "connected", ConnectionType: "direct"},
		{EntityID: "8444E4F8E71E0C90", UniqueID: 1, RTTMs: 199, ConnectionState: "connected", IsRelay: true, ConnectionType: "relay"},
		{EntityID: "86805C05C3A5458C", UniqueID: 2, RTTMs: 375, ConnectionState: "connected", ConnectionType: "direct"},
	}
	return party
}

func TestParseLobbySlotEntriesKeepsJoinSeq(t *testing.T) {
	entries := parseLobbySlotEntries(latencyJoinSeqHealth())
	if len(entries) != 4 {
		t.Fatalf("expected 4 slots, got %d (%v)", len(entries), entries)
	}
	if entry := entries[0]; entry.Entity != "28CB44AEE8F22D24" || entry.JoinSeq != 1 || !entry.HasSeq {
		t.Fatalf("slot 0 mismatch: %+v", entry)
	}
	if entry := entries[1]; entry.JoinSeq != 8 {
		t.Fatalf("slot 1 join seq should be 8, got %+v", entry)
	}
	// 被截断的最后一项只剩 "868"，没有第三段。
	if entry := entries[3]; entry.Entity != "868" || entry.HasSeq {
		t.Fatalf("truncated slot 3 mismatch: %+v", entry)
	}
}

func TestLatencyHostSlotEntityPicksEarliestJoin(t *testing.T) {
	host := latencyHostSlotEntity(parseLobbySlotEntries(latencyJoinSeqHealth()))
	if host != "28CB44AEE8F22D24" {
		t.Fatalf("host should be the earliest join (slot 0), got %q", host)
	}
	// 没有入房顺序时不能瞎猜。
	if host := latencyHostSlotEntity(map[int]latencySlotEntry{0: {Entity: "AAAA"}}); host != "" {
		t.Fatalf("without join seq the host must stay unknown, got %q", host)
	}
}

// 关键回归：房主由 id_container 的入房顺序决定，不能再用 Party 端点 unique_id 最小来猜。
func TestBuildLatencySnapshotUsesJoinSeqForHost(t *testing.T) {
	snapshot := buildLatencySnapshot("http://127.0.0.1:28810", latencyJoinSeqParty(), latencyJoinSeqHealth(), latencyTestLocalAccount)

	var leaders []LatencyPeer
	for _, player := range snapshot.Players {
		if player.Leader {
			leaders = append(leaders, player)
		}
	}
	if len(leaders) != 1 {
		t.Fatalf("exactly one leader expected, got %d (%+v)", len(leaders), leaders)
	}
	host := leaders[0]
	if normalizeEntityID(host.EntityID) != "28CB44AEE8F22D24" || host.Slot != 0 {
		t.Fatalf("leader must be the earliest joiner in slot 0, got %+v", host)
	}
	if host.Name != "與妳相戀到生命盡頭" || host.NameSource != "leader" {
		t.Fatalf("leader name should come from leader_name, got %+v", host)
	}
	// 真实样本 leader_platform = "5" 对应任天堂 Switch 2。
	if snapshot.HostPlatform != "Switch 2" || host.Platform != "Switch 2" {
		t.Fatalf("leader_platform=5 should resolve to Switch 2, got snapshot=%q host=%q", snapshot.HostPlatform, host.Platform)
	}

	// uid 最小（=1）的那个端点绝不能被当成房主。
	for _, player := range snapshot.Players {
		if normalizeEntityID(player.EntityID) == "8444E4F8E71E0C90" && player.Leader {
			t.Fatalf("peer with the smallest party unique_id must not be treated as host: %+v", player)
		}
	}

	// id_container 被截断到 "868" 时，仍然要认出槽位 3。
	for _, player := range snapshot.Players {
		if normalizeEntityID(player.EntityID) == "86805C05C3A5458C" && player.Slot != 3 {
			t.Fatalf("truncated slot fragment should still map to slot 3, got %+v", player)
		}
	}
}

func TestApplyLatencyNamesFillsUnknownPeers(t *testing.T) {
	snapshot := buildLatencySnapshot("http://127.0.0.1:28810", latencyJoinSeqParty(), latencyJoinSeqHealth(), latencyTestLocalAccount)
	names := map[string]string{
		"28CB44AEE8F22D24": "GG?",
		"8444E4F8E71E0C90": "Rewriter",
		"86805C05C3A5458C": "carlosatila998",
	}
	snapshot = applyLatencyNames(snapshot, names)

	byEntity := map[string]LatencyPeer{}
	for _, player := range snapshot.Players {
		byEntity[normalizeEntityID(player.EntityID)] = player
	}
	// 房主：游戏内昵称 + 内存里的平台昵称。
	if host := byEntity["28CB44AEE8F22D24"]; host.Name != "與妳相戀到生命盡頭（GG?）" || host.NameSource != "leader+game" {
		t.Fatalf("host row mismatch: %+v", host)
	}
	// 非房主：内存里拿到的平台昵称。
	if peer := byEntity["8444E4F8E71E0C90"]; peer.Name != "Rewriter" || peer.NameSource != "game" {
		t.Fatalf("unknown peer should be named from game memory: %+v", peer)
	}
	if peer := byEntity["86805C05C3A5458C"]; peer.Name != "carlosatila998" || peer.NameSource != "game" {
		t.Fatalf("unknown peer should be named from game memory: %+v", peer)
	}
	// 自己：Steam 昵称已经确定，内存里没有名字时保持原样。
	if self := byEntity["F7636E318D366FF4"]; self.Name != "苦瓜" || self.NameSource != "self" {
		t.Fatalf("self row mismatch: %+v", self)
	}
}

func TestApplyLatencyNamesIgnoresSameName(t *testing.T) {
	snapshot := buildLatencySnapshot("http://127.0.0.1:28810", latencyJoinSeqParty(), latencyJoinSeqHealth(), latencyTestLocalAccount)
	snapshot = applyLatencyNames(snapshot, map[string]string{"F7636E318D366FF4": "苦瓜"})
	for _, player := range snapshot.Players {
		if normalizeEntityID(player.EntityID) == "F7636E318D366FF4" {
			if player.Name != "苦瓜" || player.PlatformName != "苦瓜" || player.InGameName != "" || player.NameSource != "self" {
				t.Fatalf("same platform name from fallback scan must not invent in-game name: %+v", player)
			}
		}
	}
}

func latencyTestMemorySnapshot() latencyMemorySnapshot {
	return latencyMemorySnapshot{
		PID: 12345,
		LobbyMembers: []latencyMemLobbyMember{
			{
				EntityID:        "86F865409655059B",
				Slot:            0,
				JoinSeq:         1,
				Platform:        "Steam",
				PlatformAccount: "76561198342474722",
				PlatformName:    "Chiyo",
				IsOwner:         true,
			},
			{
				EntityID:        "DABA2FB37C18FFB9",
				Slot:            1,
				JoinSeq:         5,
				Platform:        "PS5",
				PlatformAccount: "6523567496935917240",
				PlatformName:    "a67spartanman",
			},
			{
				EntityID:        "7BF77D09A415A364",
				Slot:            2,
				JoinSeq:         3,
				Platform:        "PS5",
				PlatformAccount: "2645272095037693807",
				PlatformName:    "Noire_CPU_115",
			},
			{
				EntityID:        "F7636E318D366FF4",
				Slot:            3,
				JoinSeq:         6,
				Platform:        "Steam",
				PlatformAccount: latencyTestLocalAccount,
				PlatformName:    "苦瓜",
				IsLocal:         true,
			},
		},
		SlotInGameNames: map[int]string{
			0: "Nex",
			1: "老八",
			2: "Noire_CPU_115", // 游戏内外同名
			3: "SaveRootLocalShouldBeOverridden",
		},
		LocalInGameName: "苦瓜", // 本机游戏内外同名，且优先取 LocalProfile
	}
}

func TestBuildLatencySnapshotWithMemoryMapsInGameAndPlatformNames(t *testing.T) {
	// 即便 /health 为空（模拟任务回大厅瞬间），确定性内存仍应补齐全部 4 名玩家的双向昵称与名册。
	snapshot := buildLatencySnapshotWithMemory(
		"http://127.0.0.1:28810",
		latencyTestParty(),
		latencyBridgeHealth{},
		latencyTestLocalAccount,
		latencyTestMemorySnapshot(),
	)
	if len(snapshot.Players) != 4 {
		t.Fatalf("expected 4 players, got %d", len(snapshot.Players))
	}
	if hasMissingLatencyPlatformName(snapshot) {
		t.Fatalf("all peers should already have PlatformName from LobbyPlayFab, no heap scan needed")
	}
	if snapshot.HostName != "Nex" || snapshot.HostPlatform != "Steam" {
		t.Fatalf("host summary should be backfilled from memory, got host=%q platform=%q", snapshot.HostName, snapshot.HostPlatform)
	}
	if len(snapshot.Members) != 4 {
		t.Fatalf("roster should be populated from LobbyPlayFab even when /health is empty, got %d", len(snapshot.Members))
	}

	want := []struct {
		slot         int
		inGame       string
		platformName string
		fullName     string
		leader       bool
		local        bool
	}{
		{0, "Nex", "Chiyo", "Nex（Chiyo）", true, false},
		{1, "老八", "a67spartanman", "老八（a67spartanman）", false, false},
		{2, "Noire_CPU_115", "Noire_CPU_115", "Noire_CPU_115（Noire_CPU_115）", false, false},
		{3, "苦瓜", "苦瓜", "苦瓜（苦瓜）", false, true},
	}
	for i, tc := range want {
		p := snapshot.Players[i]
		if p.Slot != tc.slot || p.InGameName != tc.inGame || p.PlatformName != tc.platformName ||
			p.Name != tc.fullName || p.Leader != tc.leader || p.Local != tc.local || p.NameSource != "memory" {
			t.Fatalf("slot %d mismatch: got %+v, want %+v", tc.slot, p, tc)
		}
	}
}

func TestBuildLatencySnapshotSurfacesConnectingLobbyPeersImmediately(t *testing.T) {
	// 仅房主与自己建立了 Party P2P 连接，其余 2 名队友已在 LobbyPlayFab 中。
	party := latencyTestParty()
	party.Peers = party.Peers[:2] // 仅留本地(slot 3)和房主(slot 0)

	snapshot := buildLatencySnapshotWithMemory(
		"http://127.0.0.1:28810",
		party,
		latencyBridgeHealth{},
		latencyTestLocalAccount,
		latencyTestMemorySnapshot(),
	)
	if len(snapshot.Players) != 4 {
		t.Fatalf("connecting lobby members must appear immediately, got %d players", len(snapshot.Players))
	}
	// 槽位 1 和 2 应立即出现，带 connecting 状态、rtt=-1 以及完整昵称。
	for _, slot := range []int{1, 2} {
		p := snapshot.Players[slot]
		if p.Slot != slot || p.State != "connecting" || p.RTTMs != -1 {
			t.Fatalf("slot %d should be synthesized as connecting peer, got %+v", slot, p)
		}
		if p.InGameName == "" || p.PlatformName == "" {
			t.Fatalf("slot %d connecting peer should already have both names, got %+v", slot, p)
		}
	}

	// 不在房间时（InNetwork=false 且无 peers）绝不能把旧的 LobbyPlayFab 成员当成在线队友。
	offlineParty := latencyBridgeParty{OK: true, PartyHooked: true, InNetwork: false, ConnectionState: "not_in_room"}
	offlineSnap := buildLatencySnapshotWithMemory("http://127.0.0.1:28810", offlineParty, latencyBridgeHealth{}, latencyTestLocalAccount, latencyTestMemorySnapshot())
	if len(offlineSnap.Players) != 0 {
		t.Fatalf("offline party must not emit stale lobby members, got %d", len(offlineSnap.Players))
	}
}

func TestLatencyIdentityCacheRetainsNamesAcrossQuestToLobbyTransition(t *testing.T) {
	var cache latencyIdentityCache
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	// 1. 任务中：4 名玩家全部解析成功并写入缓存。
	questSnap := buildLatencySnapshotWithMemory(
		"http://127.0.0.1:28810",
		latencyTestParty(),
		latencyTestHealth(),
		latencyTestLocalAccount,
		latencyTestMemorySnapshot(),
	)
	questSnap = cache.applyAndRemember(questSnap, t0)
	if len(questSnap.Players) != 4 {
		t.Fatalf("expected 4 players in quest, got %d", len(questSnap.Players))
	}

	// 2. 切图过场（+10s）：/party 暂时断开，缓存不能被清空。
	loadingParty := latencyBridgeParty{OK: true, PartyHooked: true, InNetwork: false, ConnectionState: "not_in_room"}
	loadingSnap := buildLatencySnapshotWithMemory("http://127.0.0.1:28810", loadingParty, latencyBridgeHealth{}, latencyTestLocalAccount, latencyMemorySnapshot{})
	_ = cache.applyAndRemember(loadingSnap, t0.Add(10*time.Second))

	// 3. 回到大厅（+20s）：端点重连并换了新的 UniqueID，但 /health 和 SaveRoot/LobbyPlayFab 暂时全空。
	returnedParty := latencyTestParty()
	for i := range returnedParty.Peers {
		returnedParty.Peers[i].UniqueID += 10
	}
	returnedSnap := buildLatencySnapshotWithMemory(
		"http://127.0.0.1:28810",
		returnedParty,
		latencyBridgeHealth{},
		latencyTestLocalAccount,
		latencyMemorySnapshot{},
	)
	returnedSnap = cache.applyAndRemember(returnedSnap, t0.Add(20*time.Second))

	byEntity := map[string]LatencyPeer{}
	for _, p := range returnedSnap.Players {
		byEntity[normalizeEntityID(p.EntityID)] = p
	}
	wantByEntity := map[string]struct {
		inGame, plat, full string
	}{
		"86F865409655059B": {"Nex", "Chiyo", "Nex（Chiyo）"},
		"DABA2FB37C18FFB9": {"老八", "a67spartanman", "老八（a67spartanman）"},
		"7BF77D09A415A364": {"Noire_CPU_115", "Noire_CPU_115", "Noire_CPU_115（Noire_CPU_115）"},
		"F7636E318D366FF4": {"苦瓜", "苦瓜", "苦瓜（苦瓜）"},
	}
	for entity, want := range wantByEntity {
		p, ok := byEntity[entity]
		if !ok {
			t.Fatalf("missing entity %s after quest->lobby return", entity)
		}
		if p.InGameName != want.inGame || p.PlatformName != want.plat || p.Name != want.full {
			t.Fatalf("entity %s regressed after quest->lobby return: got %+v, want %+v", entity, p, want)
		}
		if p.NameSource != "cache" {
			t.Fatalf("entity %s restored from cache should have source=cache, got %q", entity, p.NameSource)
		}
	}

	// 4. 大厅稳定后（+25s）：实时内存重新可读，NameSource 切回 memory，且若昵称更新会同步覆盖。
	updatedMem := latencyTestMemorySnapshot()
	updatedMem.SlotInGameNames[1] = "老八改名"
	settledSnap := buildLatencySnapshotWithMemory(
		"http://127.0.0.1:28810",
		returnedParty,
		latencyTestHealth(),
		latencyTestLocalAccount,
		updatedMem,
	)
	settledSnap = cache.applyAndRemember(settledSnap, t0.Add(25*time.Second))
	for _, p := range settledSnap.Players {
		if normalizeEntityID(p.EntityID) == "DABA2FB37C18FFB9" {
			if p.InGameName != "老八改名" || p.Name != "老八改名（a67spartanman）" || p.NameSource != "memory" {
				t.Fatalf("settled live update mismatch: %+v", p)
			}
		}
	}
}

func TestLatencyIdentityCacheInvalidatesOnPlayerReplaceAndExpiry(t *testing.T) {
	var cache latencyIdentityCache
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	// 玩家 A 在槽位 1 被缓存。
	snap1 := buildLatencySnapshotWithMemory("http://127.0.0.1:28810", latencyTestParty(), latencyTestHealth(), latencyTestLocalAccount, latencyTestMemorySnapshot())
	_ = cache.applyAndRemember(snap1, t0)

	// 玩家 A（DABA2FB37C18FFB9）离开，新玩家 B（1122334455667788）顶替槽位 1，且名字尚未同步。
	replacedParty := latencyTestParty()
	replacedParty.Peers[2].EntityID = "1122334455667788"
	replacedHealth := latencyTestHealth()
	replacedHealth.LobbyProbe.LobbyProps[0].V = "7 0:86F865409655059B:1 1:1122334455667788:9 2:7BF77D09A415A364:3 3:F763"

	snap2 := buildLatencySnapshotWithMemory("http://127.0.0.1:28810", replacedParty, replacedHealth, latencyTestLocalAccount, latencyMemorySnapshot{})
	snap2 = cache.applyAndRemember(snap2, t0.Add(5*time.Second))

	for _, p := range snap2.Players {
		if normalizeEntityID(p.EntityID) == "1122334455667788" {
			if p.Slot != 1 {
				t.Fatalf("new player should occupy slot 1, got %d", p.Slot)
			}
			if p.Name != "" || p.InGameName != "" || p.PlatformName != "" || p.NameSource != "slot" {
				t.Fatalf("new player in slot 1 must NEVER inherit previous occupant's cached name: %+v", p)
			}
		}
	}

	// 超过 TTL 后旧玩家缓存应自动过期清除。
	expiredSnap := buildLatencySnapshotWithMemory("http://127.0.0.1:28810", latencyTestParty(), latencyBridgeHealth{}, latencyTestLocalAccount, latencyMemorySnapshot{})
	expiredSnap = cache.applyAndRemember(expiredSnap, t0.Add(latencyIdentityTTL+time.Minute))
	for _, p := range expiredSnap.Players {
		if normalizeEntityID(p.EntityID) == "DABA2FB37C18FFB9" && p.Name != "" {
			t.Fatalf("expired identity entry should be purged, got %+v", p)
		}
	}
}

func TestLatencyIdentityCacheDelayedResolutionMergesHalves(t *testing.T) {
	var cache latencyIdentityCache
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	// 第 1 帧：只拿到平台名，游戏内名尚未加载。
	memTick1 := latencyMemorySnapshot{
		LobbyMembers: []latencyMemLobbyMember{
			{EntityID: "DABA2FB37C18FFB9", Slot: 1, Platform: "PS5", PlatformName: "Rewriter"},
		},
	}
	snap1 := buildLatencySnapshotWithMemory("http://127.0.0.1:28810", latencyTestParty(), latencyBridgeHealth{}, latencyTestLocalAccount, memTick1)
	snap1 = cache.applyAndRemember(snap1, t0)

	// 第 2 帧：SaveRoot 拿到游戏内名，而 LobbyPlayFab 瞬时未读到平台名 → 合并为双名。
	memTick2 := latencyMemorySnapshot{
		SlotInGameNames: map[int]string{1: "莉莉"},
	}
	snap2 := buildLatencySnapshotWithMemory("http://127.0.0.1:28810", latencyTestParty(), latencyTestHealth(), latencyTestLocalAccount, memTick2)
	snap2 = cache.applyAndRemember(snap2, t0.Add(time.Second))

	for _, p := range snap2.Players {
		if normalizeEntityID(p.EntityID) == "DABA2FB37C18FFB9" {
			if p.InGameName != "莉莉" || p.PlatformName != "Rewriter" || p.Name != "莉莉（Rewriter）" {
				t.Fatalf("delayed merge failed: got %+v", p)
			}
		}
	}
}

func TestLatencyMemParsersAndAOBResolver(t *testing.T) {
	// 1. MSVC std::string SSO（<16 字节）与堆分配（>=16 字节）。
	sso := make([]byte, 0x20)
	copy(sso, []byte("苦瓜"))
	binary.LittleEndian.PutUint64(sso[0x10:0x18], uint64(len("苦瓜")))
	binary.LittleEndian.PutUint64(sso[0x18:0x20], 15)
	if got := parseLatencyMSVCString(sso, nil); got != "苦瓜" {
		t.Fatalf("SSO string mismatch: got %q", got)
	}

	heapText := "VeryLongPlayerNickname_2026"
	heapStr := make([]byte, 0x20)
	binary.LittleEndian.PutUint64(heapStr[0x00:0x08], 0x200000)
	binary.LittleEndian.PutUint64(heapStr[0x10:0x18], uint64(len(heapText)))
	binary.LittleEndian.PutUint64(heapStr[0x18:0x20], 31)
	gotHeap := parseLatencyMSVCString(heapStr, func(addr uintptr, size uint64) ([]byte, error) {
		if addr != 0x200000 {
			t.Fatalf("unexpected heap ptr 0x%X", addr)
		}
		return []byte(heapText), nil
	})
	if gotHeap != heapText {
		t.Fatalf("heap string mismatch: got %q, want %q", gotHeap, heapText)
	}

	// 2. PlayFabLobbyMember（0x60 字节）解析（实测活跃成员 +0x00 为 0）。
	memberRaw := make([]byte, 0x60)
	memberRaw[0x00] = 0 // 实测活跃成员为 0
	memberRaw[0x01] = 0 // is_local
	memberRaw[0x02] = 1 // is_owner
	entityStr := "86F865409655059B"
	binary.LittleEndian.PutUint64(memberRaw[0x08:0x10], 0x300000)
	binary.LittleEndian.PutUint64(memberRaw[0x18:0x20], uint64(len(entityStr)))
	binary.LittleEndian.PutUint64(memberRaw[0x20:0x28], 31)
	binary.LittleEndian.PutUint32(memberRaw[0x28:0x2C], 0) // slot 0
	binary.LittleEndian.PutUint32(memberRaw[0x2C:0x30], 1) // joinSeq 1
	binary.LittleEndian.PutUint32(memberRaw[0x30:0x34], 1) // Steam
	binary.LittleEndian.PutUint64(memberRaw[0x38:0x40], 76561198342474722)
	copy(memberRaw[0x40:], []byte("Chiyo"))
	binary.LittleEndian.PutUint64(memberRaw[0x50:0x58], 5)
	binary.LittleEndian.PutUint64(memberRaw[0x58:0x60], 15)

	parsed, ok := parseLatencyLobbyMember(memberRaw, 0x28, func(addr uintptr, size uint64) ([]byte, error) {
		return []byte(entityStr), nil
	})
	if !ok || parsed.EntityID != entityStr || parsed.Slot != 0 || parsed.JoinSeq != 1 ||
		parsed.Platform != "Steam" || parsed.PlatformAccount != "76561198342474722" ||
		parsed.PlatformName != "Chiyo" || !parsed.IsOwner || parsed.IsLocal {
		t.Fatalf("lobby member parse mismatch: ok=%v %+v", ok, parsed)
	}

	// 2b. PlayFabLobbyMember 平台枚举边界：Switch 2 (5)、Windows (0)、未同步全零 (0+空账号/空名)、未设置 (0xFFFFFFFF)、保留值 (4)。
	platformCases := []struct {
		name         string
		rawPlatform  uint32
		account      uint64
		platformName string
		want         string
	}{
		{"Switch 2 (5)", 5, 9000123456789, "LinkNS2", "Switch 2"},
		{"Windows (0) with account+name", 0, 1000123456789, "WinPlayer", "Windows"},
		{"Windows (0) with name only", 0, 0, "WinPlayer", "Windows"},
		{"Zero-initialized unsynced (0, no account/name)", 0, 0, "", ""},
		{"Unset (0xFFFFFFFF -> -1)", 0xFFFFFFFF, 9000123456789, "PendingPeer", ""},
		{"Reserved (4)", 4, 9000123456789, "ReservedPeer", ""},
	}
	for _, tc := range platformCases {
		buf := make([]byte, 0x60)
		binary.LittleEndian.PutUint64(buf[0x08:0x10], 0x300000)
		binary.LittleEndian.PutUint64(buf[0x18:0x20], uint64(len(entityStr)))
		binary.LittleEndian.PutUint64(buf[0x20:0x28], 31)
		binary.LittleEndian.PutUint32(buf[0x28:0x2C], 1)
		binary.LittleEndian.PutUint32(buf[0x2C:0x30], 2)
		binary.LittleEndian.PutUint32(buf[0x30:0x34], tc.rawPlatform)
		binary.LittleEndian.PutUint64(buf[0x38:0x40], tc.account)
		if tc.platformName != "" {
			copy(buf[0x40:], []byte(tc.platformName))
			binary.LittleEndian.PutUint64(buf[0x50:0x58], uint64(len(tc.platformName)))
			binary.LittleEndian.PutUint64(buf[0x58:0x60], 15)
		}
		got, ok := parseLatencyLobbyMember(buf, 0x28, func(addr uintptr, size uint64) ([]byte, error) {
			return []byte(entityStr), nil
		})
		if !ok {
			t.Fatalf("%s: expected valid lobby member", tc.name)
		}
		if got.Platform != tc.want {
			t.Fatalf("%s: Platform = %q, want %q (%+v)", tc.name, got.Platform, tc.want, got)
		}
	}

	// 3. AI 同伴过滤校验。
	if !isValidLatencyCharaEntry(1, 0x1234, 4, true, 1) {
		t.Fatalf("online remote chara should be valid")
	}
	if isValidLatencyCharaEntry(1, 0x1234, 5, true, 0) {
		t.Fatalf("AI companion (record_mode=5) must be rejected")
	}
	if isValidLatencyCharaEntry(1, 0x1234, 0, true, 0) {
		t.Fatalf("offline snapshot (is_online=0, record_mode!=4) must be rejected")
	}
	if isValidLatencyCharaEntry(1, latencyCharaSentinelID, 4, true, 1) {
		t.Fatalf("sentinel chara_id must be rejected")
	}

	// 4. 合成 .text 段验证全部 8 条 AOB 特征码与偏移解析。
	textRVA := uint32(0x1000)
	text := make([]byte, 0x2000)
	emitAOB := func(pos int, sig string) int {
		pat, _ := parseLatencyAOB(sig)
		copy(text[pos:], pat)
		return pos
	}
	putRel := func(matchOff, dispOff int, targetRVA uint32) {
		disp := int32(int64(targetRVA) - (int64(textRVA) + int64(matchOff) + int64(dispOff) + 4))
		binary.LittleEndian.PutUint32(text[matchOff+dispOff:matchOff+dispOff+4], uint32(disp))
	}

	p1 := emitAOB(0x100, aobLobbyMgrPtr)
	putRel(p1, 40, 0x7AF2DF8)

	p2 := emitAOB(0x200, aobLobbyOwnerSlotFn)
	binary.LittleEndian.PutUint32(text[p2+3:p2+7], 0x180)
	binary.LittleEndian.PutUint32(text[p2+10:p2+14], 0x188)
	text[p2+41] = 0x60
	text[p2+50] = 0x28

	p3 := emitAOB(0x300, aobSaveRootPtr)
	putRel(p3, 3, 0x7D28478)

	p4 := emitAOB(0x400, aobSaveRootTables)
	binary.LittleEndian.PutUint32(text[p4+3:p4+7], 0xDC0)
	binary.LittleEndian.PutUint32(text[p4+50:p4+54], 0xD40)

	p5 := emitAOB(0x500, aobDeserializeProfile)
	binary.LittleEndian.PutUint32(text[p5+16:p5+20], 0x34F8)
	binary.LittleEndian.PutUint32(text[p5+33:p5+37], 0x3524)
	binary.LittleEndian.PutUint32(text[p5+45:p5+49], 0x3528)

	p6 := emitAOB(0x600, aobLocalProfilePtr)
	putRel(p6, 3, 0x7D2AD10)

	p7 := emitAOB(0x700, aobLocalNameCase)
	jeTarget := 0x780
	binary.LittleEndian.PutUint32(text[p7+9:p7+13], uint32(int32(jeTarget-(p7+13))))
	text[jeTarget], text[jeTarget+1], text[jeTarget+2] = 0x48, 0x81, 0xC6
	binary.LittleEndian.PutUint32(text[jeTarget+3:jeTarget+7], 0x434)

	p8 := emitAOB(0x900, aobSBASlotHandles)
	putRel(p8, 10, 0x712F900)
	putRel(p8, 21, 0x711A548)

	gotOff := resolveLatencyMemOffsetsFromText(text, textRVA)
	if !gotOff.hasLobby || gotOff.lobbyMgrPtrRVA != 0x7AF2DF8 || gotOff.lobbyVecBegin != 0x180 ||
		gotOff.lobbyVecEnd != 0x188 || gotOff.lobbyMemberStride != 0x60 || gotOff.lobbySlotOff != 0x28 {
		t.Fatalf("lobby AOB offsets mismatch: %+v", gotOff)
	}
	if !gotOff.hasSaveRoot || gotOff.saveRootRVA != 0x7D28478 || gotOff.onlineTableOff != 0xDC0 ||
		gotOff.activeTableOff != 0xD40 || gotOff.charaNameOff != 0x34F8 ||
		gotOff.charaSlotOff != 0x3524 || gotOff.charaIDOff != 0x3528 {
		t.Fatalf("saveRoot AOB offsets mismatch: %+v", gotOff)
	}
	if !gotOff.hasLocalProfile || gotOff.localProfilePtrRVA != 0x7D2AD10 || gotOff.localNameOff != 0x434 {
		t.Fatalf("localProfile AOB offsets mismatch: %+v", gotOff)
	}
	if !gotOff.hasSBA || gotOff.sbaSlotHandlesRVA != 0x712F900 || gotOff.entityTableRVA != 0x711A548 {
		t.Fatalf("SBA AOB offsets mismatch: %+v", gotOff)
	}

	// 5. PE .text 解析测试。
	pe := make([]byte, 0x400)
	pe[0], pe[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(pe[0x3C:0x40], 0x80)
	copy(pe[0x80:], []byte{'P', 'E', 0, 0})
	binary.LittleEndian.PutUint16(pe[0x80+6:0x80+8], 1)
	binary.LittleEndian.PutUint16(pe[0x80+20:0x80+22], 0xF0)
	sec := pe[0x80+24+0xF0:]
	copy(sec[0:8], []byte(".text\x00\x00\x00"))
	binary.LittleEndian.PutUint32(sec[8:12], 0x2000000)
	binary.LittleEndian.PutUint32(sec[12:16], 0x1000)
	rva, size, ok := findPETextSection(pe)
	if !ok || rva != 0x1000 || size != 0x2000000 {
		t.Fatalf("PE .text parse mismatch: ok=%v rva=0x%X size=0x%X", ok, rva, size)
	}
}

func TestLatencyNameResolverPerEntityCacheSurvivesPeerSetChange(t *testing.T) {
	// 保存并恢复全局状态，防止影响其它测试。
	latencyNames.mu.Lock()
	oldResolved := latencyNames.resolved
	oldMiss := latencyNames.lastMiss
	oldPending := latencyNames.pending
	oldRefreshing := latencyNames.refreshing
	latencyNames.resolved = map[string]latencyCachedScanName{}
	latencyNames.lastMiss = map[string]time.Time{}
	latencyNames.pending = map[string]struct{}{}
	latencyNames.refreshing = true // 阻止测试期间真正启动进程扫描 goroutine
	latencyNames.mu.Unlock()
	defer func() {
		latencyNames.mu.Lock()
		latencyNames.resolved = oldResolved
		latencyNames.lastMiss = oldMiss
		latencyNames.pending = oldPending
		latencyNames.refreshing = oldRefreshing
		latencyNames.mu.Unlock()
	}()

	seedLatencyScanCache(map[string]string{
		"86F865409655059B": "Chiyo",
		"DABA2FB37C18FFB9": "a67spartanman",
	})
	// 房间新增了第 3 名玩家（实体ID 集合变化），已缓存的前 2 名玩家必须立刻返回而不是被清空成 nil。
	got := latencyGameNames([]string{"86F865409655059B", "DABA2FB37C18FFB9", "7BF77D09A415A364"})
	if got["86F865409655059B"] != "Chiyo" || got["DABA2FB37C18FFB9"] != "a67spartanman" {
		t.Fatalf("cached entity names must survive peer set changes, got %v", got)
	}
	latencyNames.mu.Lock()
	_, queued := latencyNames.pending["7BF77D09A415A364"]
	latencyNames.mu.Unlock()
	if !queued {
		t.Fatalf("new unresolved peer should be queued in pending while scan is in flight")
	}
}

func makeTestLatencyPartyShm() []byte {
	buf := make([]byte, latencyShmSize)
	binary.LittleEndian.PutUint32(buf[0:4], latencyShmMagic)
	binary.LittleEndian.PutUint32(buf[4:8], latencyShmVersion)
	binary.LittleEndian.PutUint32(buf[8:12], 4) // even seqlock
	binary.LittleEndian.PutUint32(buf[12:16], latencyShmSize)
	binary.LittleEndian.PutUint64(buf[16:24], 987654)
	binary.LittleEndian.PutUint32(buf[24:28], 4242)
	binary.LittleEndian.PutUint32(buf[28:32], 0x0F) // Alive|PartyDllLoaded|ManagerResolved|InNetwork
	binary.LittleEndian.PutUint32(buf[32:36], 0)
	binary.LittleEndian.PutUint32(buf[36:40], 48) // relay_rtt_ms
	buf[40] = 1                                   // party_ready
	buf[41] = 1                                   // in_network
	buf[42] = 4                                   // peer_count
	copy(buf[48:80], []byte("connected"))
	copy(buf[80:112], []byte("JapanEast"))
	copy(buf[112:176], []byte("F7636E318D366FF4"))

	putPeer := func(idx int, local, isRelay, known byte, uid uint32, rtt int32, state, ctype, entity string) {
		p := buf[latencyShmPeersOffset+idx*latencyShmPeerSize:]
		p[0] = 1 // valid
		p[1] = local
		p[2] = isRelay
		p[3] = known
		binary.LittleEndian.PutUint32(p[4:8], uid)
		binary.LittleEndian.PutUint32(p[8:12], uint32(rtt))
		copy(p[16:40], []byte(state))
		copy(p[40:64], []byte(ctype))
		copy(p[64:128], []byte(entity))
	}
	putPeer(0, 0, 0, 1, 1, 62, "connected", "direct", "86F865409655059B")
	putPeer(1, 0, 1, 1, 2, 185, "connected", "relay", "DABA2FB37C18FFB9")
	putPeer(2, 0, 0, 1, 3, 94, "connected", "", "7BF77D09A415A364") // empty ctype -> inferred from known+isRelay
	putPeer(3, 1, 0, 0, 4, -1, "connected", "", "F7636E318D366FF4")
	return buf
}

func TestParseLatencyPartyShmValidAndErrors(t *testing.T) {
	raw := makeTestLatencyPartyShm()
	party, meta, err := parseLatencyPartyShm(raw, 4242)
	if err != nil {
		t.Fatalf("parseLatencyPartyShm failed: %v", err)
	}
	if !party.OK || !party.PartyHooked || !party.InNetwork || party.Region != "JapanEast" ||
		party.RelayRTTMs != 48 || party.ConnectionState != "connected" || party.LocalEntityID != "F7636E318D366FF4" {
		t.Fatalf("unexpected header parse: %+v meta=%+v", party, meta)
	}
	if len(party.Peers) != 4 {
		t.Fatalf("expected 4 peers, got %d", len(party.Peers))
	}
	if party.Peers[0].RTTMs != 62 || party.Peers[0].IsRelay || party.Peers[0].ConnectionType != "direct" {
		t.Fatalf("peer 0 mismatch: %+v", party.Peers[0])
	}
	if party.Peers[1].RTTMs != 185 || !party.Peers[1].IsRelay || party.Peers[1].ConnectionType != "relay" {
		t.Fatalf("peer 1 mismatch: %+v", party.Peers[1])
	}
	if party.Peers[2].ConnectionType != "direct" {
		t.Fatalf("peer 2 connection type should infer direct when known=1 && is_relay=0, got %+v", party.Peers[2])
	}
	if !party.Peers[3].Local || party.Peers[3].RTTMs != -1 {
		t.Fatalf("peer 3 local mismatch: %+v", party.Peers[3])
	}

	// 校验奇数 seqlock（正在写入）、PID 不匹配、magic 错误与未存活标志均被拒绝。
	badSeq := append([]byte(nil), raw...)
	binary.LittleEndian.PutUint32(badSeq[8:12], 5)
	if _, _, err := parseLatencyPartyShm(badSeq, 4242); err == nil {
		t.Fatalf("odd seqlock must be rejected")
	}
	if _, _, err := parseLatencyPartyShm(raw, 9999); err == nil {
		t.Fatalf("mismatched PID must be rejected")
	}
	dead := append([]byte(nil), raw...)
	binary.LittleEndian.PutUint32(dead[28:32], 0)
	if _, _, err := parseLatencyPartyShm(dead, 4242); err == nil {
		t.Fatalf("dead collector flag must be rejected")
	}
	if _, _, err := parseLatencyPartyShm(raw[:100], 4242); err == nil {
		t.Fatalf("truncated buffer must be rejected")
	}
}

func TestStandaloneBuiltinLatencySnapshotWithoutHealth(t *testing.T) {
	party, _, err := parseLatencyPartyShm(makeTestLatencyPartyShm(), 4242)
	if err != nil {
		t.Fatalf("parse shm: %v", err)
	}
	// 零 /health HTTP 数据，仅凭内置 patch_core.dll PartyWin 共享内存 + 确定性游戏内存快照即可完整展示。
	snap := buildLatencySnapshotWithMemory("", party, latencyBridgeHealth{}, latencyTestLocalAccount, latencyTestMemorySnapshot())
	snap.Source = "builtin"

	if !snap.OK || !snap.InParty || snap.Source != "builtin" || snap.Region != "JapanEast" || snap.RelayRTTMs != 48 {
		t.Fatalf("standalone snapshot header mismatch: %+v", snap)
	}
	if snap.HostName != "Nex" || snap.HostPlatform != "Steam" {
		t.Fatalf("standalone host summary missing without /health: host=%q platform=%q", snap.HostName, snap.HostPlatform)
	}
	if len(snap.Players) != 4 || len(snap.Members) != 4 {
		t.Fatalf("expected 4 players & 4 members without /health, got players=%d members=%d", len(snap.Players), len(snap.Members))
	}
	if snap.Players[0].Name != "Nex（Chiyo）" || snap.Players[0].RTTMs != 62 || snap.Players[0].Relay {
		t.Fatalf("host peer mismatch: %+v", snap.Players[0])
	}
	if snap.Players[1].Name != "老八（a67spartanman）" || snap.Players[1].RTTMs != 185 || !snap.Players[1].Relay {
		t.Fatalf("remote relay peer mismatch: %+v", snap.Players[1])
	}
	if snap.Players[3].Name != "苦瓜（苦瓜）" || !snap.Players[3].Local || snap.Players[3].RTTMs != -1 {
		t.Fatalf("local peer mismatch: %+v", snap.Players[3])
	}
}

func TestSelectLatencyPartySourcePriorityAndFallback(t *testing.T) {
	builtinParty := latencyBridgeParty{OK: true, InNetwork: true, Region: "JapanEast"}
	extParty := latencyBridgeParty{OK: true, InNetwork: true, Region: "WestEurope"}

	// 1. 内置可用时优先选 builtin，不调用外部 HTTP 桥。
	extCalled := false
	p, _, src, errMsg := selectLatencyPartySource(
		func() (latencyBridgeParty, bool, string) { return builtinParty, true, "" },
		func() (latencyBridgeParty, latencyBridgeHealth, bool) {
			extCalled = true
			return extParty, latencyBridgeHealth{}, true
		},
	)
	if src != "builtin" || p.Region != "JapanEast" || errMsg != "" || extCalled {
		t.Fatalf("builtin should take priority without calling external: src=%q region=%q extCalled=%v", src, p.Region, extCalled)
	}

	// 2. 内置不可用、外部桥可用时平滑降级到 external。
	p, _, src, errMsg = selectLatencyPartySource(
		func() (latencyBridgeParty, bool, string) { return latencyBridgeParty{}, false, "builtin unavailable" },
		func() (latencyBridgeParty, latencyBridgeHealth, bool) { return extParty, latencyBridgeHealth{}, true },
	)
	if src != "external" || p.Region != "WestEurope" || errMsg != "" {
		t.Fatalf("should fall back to external bridge: src=%q region=%q err=%q", src, p.Region, errMsg)
	}

	// 3. 两者均不可用时返回内置错误提示，不再强制要求 xinput9_1_0.dll。
	_, _, src, errMsg = selectLatencyPartySource(
		func() (latencyBridgeParty, bool, string) { return latencyBridgeParty{}, false, "未检测到游戏进程，请先启动游戏" },
		func() (latencyBridgeParty, latencyBridgeHealth, bool) { return latencyBridgeParty{}, latencyBridgeHealth{}, false },
	)
	if src != "" || errMsg != "未检测到游戏进程，请先启动游戏" {
		t.Fatalf("disconnected status mismatch: src=%q err=%q", src, errMsg)
	}
}

func TestValidateLatencyKickRequestPermissionsAndTargets(t *testing.T) {
	hostSnap := LatencySnapshot{
		OK:          true,
		InParty:     true,
		LocalIsHost: true,
		Players: []LatencyPeer{
			{EntityID: "AAAA1111BBBB2222", UniqueID: 1, Slot: 0, Local: true, Leader: true},
			{EntityID: "CCCC3333DDDD4444", UniqueID: 2, Slot: 1, Local: false, Leader: false},
		},
	}
	hostMem := latencyMemorySnapshot{
		LobbyMembers: []latencyMemLobbyMember{
			{EntityID: "AAAA1111BBBB2222", Slot: 0, IsLocal: true, IsOwner: true},
			{EntityID: "CCCC3333DDDD4444", Slot: 1, IsLocal: false, IsOwner: false},
		},
	}

	// 1. 房主踢出远端队友应通过校验。
	ent, slot, uid, err := validateLatencyKickRequest(hostSnap, hostMem, "cccc3333dddd4444", -1, 0)
	if err != nil {
		t.Fatalf("host kicking remote peer should succeed, got err=%v", err)
	}
	if ent != "CCCC3333DDDD4444" || slot != 1 || uid != 2 {
		t.Fatalf("unexpected resolved target: ent=%q slot=%d uid=%d", ent, slot, uid)
	}

	// 2. 不能踢出自己。
	if _, _, _, err := validateLatencyKickRequest(hostSnap, hostMem, "AAAA1111BBBB2222", 0, 1); err == nil {
		t.Fatalf("kicking self must fail")
	}

	// 3. 非房主（即使快照里 LocalIsHost 误标）在 LobbyPlayFab 显示非房主时必须拒绝。
	nonHostMem := latencyMemorySnapshot{
		LobbyMembers: []latencyMemLobbyMember{
			{EntityID: "AAAA1111BBBB2222", Slot: 0, IsLocal: true, IsOwner: false},
			{EntityID: "CCCC3333DDDD4444", Slot: 1, IsLocal: false, IsOwner: true},
		},
	}
	if _, _, _, err := validateLatencyKickRequest(hostSnap, nonHostMem, "CCCC3333DDDD4444", 1, 2); err == nil {
		t.Fatalf("non-host must not be allowed to kick")
	}

	// 4. 非房主快照直接拒绝。
	clientSnap := hostSnap
	clientSnap.LocalIsHost = false
	if _, _, _, err := validateLatencyKickRequest(clientSnap, latencyMemorySnapshot{}, "CCCC3333DDDD4444", 1, 2); err == nil {
		t.Fatalf("non-host snapshot must fail")
	}

	// 5. 未在房内拒绝。
	offlineSnap := hostSnap
	offlineSnap.InParty = false
	if _, _, _, err := validateLatencyKickRequest(offlineSnap, hostMem, "CCCC3333DDDD4444", 1, 2); err == nil {
		t.Fatalf("not-in-party snapshot must fail")
	}

	// 6. 不存在的目标拒绝。
	if _, _, _, err := validateLatencyKickRequest(hostSnap, hostMem, "FFFF999900001111", 2, 9); err == nil {
		t.Fatalf("unknown target must fail")
	}
}

func TestPartyCmdShmHeaderAndResultErrors(t *testing.T) {
	buf := make([]byte, partyCmdShmSize)
	binary.LittleEndian.PutUint32(buf[0:4], partyCmdShmMagic)
	binary.LittleEndian.PutUint32(buf[4:8], partyCmdShmVersion)
	binary.LittleEndian.PutUint32(buf[8:12], partyCmdShmSize)
	binary.LittleEndian.PutUint32(buf[12:16], 4321)
	binary.LittleEndian.PutUint32(buf[16:20], 1)

	if err := validatePartyCmdHeader(buf, 4321); err != nil {
		t.Fatalf("valid header failed: %v", err)
	}
	if err := validatePartyCmdHeader(buf, 9999); err == nil {
		t.Fatalf("mismatched PID should fail")
	}
	binary.LittleEndian.PutUint32(buf[16:20], 0)
	if err := validatePartyCmdHeader(buf, 4321); err == nil {
		t.Fatalf("ready=0 should fail")
	}

	if err := partyCmdResultError(partyCmdResultOk, 0); err != nil {
		t.Fatalf("resultOk should return nil, got %v", err)
	}
	if err := partyCmdResultError(partyCmdResultTargetEpNotFound, 0); err == nil {
		t.Fatalf("targetEpNotFound should return error")
	}
	if err := partyCmdResultError(partyCmdResultSendFailed, 0x1234); err == nil {
		t.Fatalf("sendFailed should return error")
	}
}

func TestBuildLatencySnapshotSetsLocalIsHost(t *testing.T) {
	party := latencyTestParty()
	memHost := latencyMemorySnapshot{
		LobbyMembers: []latencyMemLobbyMember{
			{EntityID: "F7636E318D366FF4", Slot: 0, JoinSeq: 1, Platform: "Steam", PlatformName: "苦瓜", IsLocal: true, IsOwner: true},
			{EntityID: "86F865409655059B", Slot: 1, JoinSeq: 2, Platform: "PS5", PlatformName: "Ally", IsLocal: false, IsOwner: false},
		},
	}
	snapHost := buildLatencySnapshotWithMemory("", party, latencyBridgeHealth{}, latencyTestLocalAccount, memHost)
	if !snapHost.LocalIsHost {
		t.Fatalf("expected LocalIsHost=true when local lobby member is owner")
	}

	memClient := latencyMemorySnapshot{
		LobbyMembers: []latencyMemLobbyMember{
			{EntityID: "86F865409655059B", Slot: 0, JoinSeq: 1, Platform: "PS5", PlatformName: "Host", IsLocal: false, IsOwner: true},
			{EntityID: "F7636E318D366FF4", Slot: 1, JoinSeq: 2, Platform: "Steam", PlatformName: "苦瓜", IsLocal: true, IsOwner: false},
		},
	}
	snapClient := buildLatencySnapshotWithMemory("", party, latencyBridgeHealth{}, latencyTestLocalAccount, memClient)
	if snapClient.LocalIsHost {
		t.Fatalf("expected LocalIsHost=false when remote lobby member is owner")
	}
}
