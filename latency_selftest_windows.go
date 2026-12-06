//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// runLatencyOverlaySelfTest 仅用于本地排查：创建悬浮窗、喂一份假数据、6 秒后关闭，
// 并把关键结果写进 %TEMP%\gbfr-latency-overlay.log。
// 用法：gbfrPlayerInfoEdit.exe --latency-overlay-selftest
func runLatencyOverlaySelfTest() {
	overlay := newLatencyOverlayWindow()
	if err := overlay.start(); err != nil {
		fmt.Println("overlay start failed:", err)
		return
	}
	overlay.setScale(100)
	overlay.setOpacity(62)
	overlay.setTextOpacity(100)
	overlay.setSnapshot(LatencySnapshot{
		OK:              true,
		InParty:         true,
		Region:          "JapanEast",
		RelayRTTMs:      35,
		ConnectionState: "connected",
		PlayerCount:     4,
		HostName:        "Nex",
		Players: []LatencyPeer{
			{Name: "Nex（Chiyo）", InGameName: "Nex", PlatformName: "Chiyo", RTTMs: 42, Relay: false, Slot: 0, Leader: true, UniqueID: 1, NameSource: "memory"},
			{Name: "菲莉（Alice）", InGameName: "菲莉", PlatformName: "Alice", RTTMs: 527, Relay: true, Slot: 1, UniqueID: 2, NameSource: "memory"},
			{Name: "", RTTMs: 248, Relay: false, Slot: 2, UniqueID: 3, NameSource: "slot"},
			{Name: "苦瓜（苦瓜）", InGameName: "苦瓜", PlatformName: "苦瓜", RTTMs: 176, Relay: false, Slot: 3, Local: true, UniqueID: 4, NameSource: "memory"},
		},
	})
	// 同时创建一个普通（非分层）窗口做对照：如果它能出现在截图里，说明进程窗口没问题。
	plain := createPlainProbeWindow(2310, 220, 200, 80)
	time.Sleep(6 * time.Second)
	_ = plain
	overlay.stop()
	time.Sleep(300 * time.Millisecond)
	fmt.Println("log:", filepath.Join(os.TempDir(), "gbfr-latency-overlay.log"))
}

// runLatencyOverlayLive 用真实游戏内桥的数据跑悬浮窗（不开主界面），
// 每秒把快照打到 stdout，方便核对“槽位 / 名字 / 延迟”的对应关系。
// 用法：gbfrPlayerInfoEdit.exe --latency-overlay-live
func runLatencyOverlayLive() {
	app := NewApp()
	overlay := newLatencyOverlayWindow()
	overlay.onPlacement = app.persistLatencyOverlayPlacement
	app.latencyOverlay = overlay
	if err := overlay.start(); err != nil {
		fmt.Println("overlay start failed:", err)
		return
	}
	overlay.setScale(100)
	overlay.setOpacity(62)
	overlay.setTextOpacity(100)
	fmt.Println("bridge:", app.latencyBridgeURL(), " localSteamAccount:", app.latencyLocalAccountID())
	for round := 0; ; round++ {
		snapshot := app.LatencySnapshot()
		overlay.setSnapshot(snapshot)
		if round%5 == 0 {
			fmt.Printf("[%s] ok=%v inParty=%v state=%s region=%s relay=%dms players=%d host=%q err=%q\n",
				snapshot.UpdatedAt, snapshot.OK, snapshot.InParty, snapshot.ConnectionState,
				snapshot.Region, snapshot.RelayRTTMs, len(snapshot.Players), snapshot.HostName, snapshot.Error)
			for _, player := range snapshot.Players {
				fmt.Printf("   slot=%d entity=%s uid=%d rtt=%dms relay=%v local=%v leader=%v name=%q inGame=%q platName=%q source=%s platform=%s\n",
					player.Slot, player.EntityID, player.UniqueID, player.RTTMs, player.Relay,
					player.Local, player.Leader, player.Name, player.InGameName, player.PlatformName, player.NameSource, player.Platform)
			}
			for _, member := range snapshot.Members {
				fmt.Printf("   member account=%s name=%q platform=%s slot=%d local=%v leader=%v\n",
					member.Account, member.Name, member.Platform, member.Slot, member.Local, member.Leader)
			}
		}
		time.Sleep(time.Second)
	}
}

// createPlainProbeWindow 创建一个纯色普通窗口，仅用于对照测试。
func createPlainProbeWindow(x, y, w, h int) syscall.Handle {
	className, _ := syscall.UTF16PtrFromString("GBFRPlainProbeWindow")
	instance, _, _ := procGetModuleHandleW.Call(0)
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   plainProbeProc,
		hInstance:     syscall.Handle(instance),
		hbrBackground: 0,
		lpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExTopmost|wsExToolWindow, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)),
		wsPopup|0x10000000 /*WS_VISIBLE*/, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, instance, 0)
	latencyOverlayLog("plain probe hwnd=0x%x at (%d,%d)", hwnd, x, y)
	return syscall.Handle(hwnd)
}

var plainProbeProc = syscall.NewCallback(func(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmPaint {
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		var rc rect
		procGetClientRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)))
		brush, _, _ := procCreateSolidBrush.Call(latencyColorRefRGB(255, 0, 255))
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
		procDeleteObject.Call(brush)
		procEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
})

// runLatencyNamesProbe 打印一次「槽位 / 端点 / 名字」解析结果和内存扫描统计，
// 用来核对非房主玩家到底有没有被补上名字。
// 用法：gbfrPlayerInfoEdit.exe --latency-names-probe
func runLatencyNamesProbe() {
	app := NewApp()
	snapshot := app.LatencySnapshot()
	fmt.Printf("bridge=%s ok=%v inParty=%v state=%s players=%d err=%q\n",
		snapshot.BridgeURL, snapshot.OK, snapshot.InParty, snapshot.ConnectionState, len(snapshot.Players), snapshot.Error)
	ids := make([]string, 0, len(snapshot.Players))
	mem := readLatencyMemorySnapshot()
	fmt.Printf("mem: pid=%d lobbyMembers=%d slotInGame=%v localInGame=%q err=%q\n",
		mem.PID, len(mem.LobbyMembers), mem.SlotInGameNames, mem.LocalInGameName, mem.Err)
	for _, member := range mem.LobbyMembers {
		fmt.Printf("  mem-lobby slot=%d entity=%s joinSeq=%d local=%v owner=%v plat=%s acct=%s platName=%q\n",
			member.Slot, member.EntityID, member.JoinSeq, member.IsLocal, member.IsOwner,
			member.Platform, member.PlatformAccount, member.PlatformName)
	}
	for _, player := range snapshot.Players {
		fmt.Printf("  slot=%d entity=%s uid=%d rtt=%dms relay=%v local=%v leader=%v name=%q inGame=%q platName=%q source=%s\n",
			player.Slot, player.EntityID, player.UniqueID, player.RTTMs, player.Relay,
			player.Local, player.Leader, player.Name, player.InGameName, player.PlatformName, player.NameSource)
		if entity := normalizeEntityID(player.EntityID); entity != "" {
			ids = append(ids, entity)
		}
	}
	if len(ids) == 0 {
		if len(snapshot.Players) == 0 {
			fmt.Println("当前不在联机房间中，没有端点需要解析")
		} else {
			fmt.Println("所有端点都已经有名字，不需要扫内存")
		}
		return
	}
	names, stats := latencyGameNamesDebug(ids)
	fmt.Printf("scan: bytes=%d anchors=%d noisy=%d elapsed=%v err=%q\n",
		stats.scanned, stats.anchors, stats.noisy, stats.elapsed, stats.err)
	for _, id := range ids {
		fmt.Printf("  resolve %s -> %q\n", id, names[id])
		for _, vote := range stats.tallies[id] {
			fmt.Printf("      vote %-24q x%d\n", vote.name, vote.votes)
		}
	}

	// 把结果灌进缓存，再拉一份快照看最终展示效果。
	seedLatencyScanCache(names)
	app.latencySnapMu.Lock()
	app.latencySnapAt = time.Time{}
	app.latencySnapMu.Unlock()
	final := app.LatencySnapshot()
	fmt.Println("最终展示：")
	for _, player := range final.Players {
		fmt.Printf("  slot=%d entity=%s name=%q inGame=%q platName=%q source=%s platform=%s\n",
			player.Slot, player.EntityID, player.Name, player.InGameName, player.PlatformName, player.NameSource, player.Platform)
	}
}
