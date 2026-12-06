//go:build windows

package main

import "testing"

func TestComputeResponsiveOverlayScale(t *testing.T) {
	// 4 人房间在 100% 下的基准尺寸约为 320x201。
	s100 := computeResponsiveOverlayScale(320, 201, 4, 100, true)
	if s100 < 95 || s100 > 105 {
		t.Fatalf("320x201 (4 rows) expected ~100%% scale, got %d%%", s100)
	}

	// 拖拽放大 1.5 倍：字号应随窗口等比放大到 ~150%，且不纵向裁切。
	s150 := computeResponsiveOverlayScale(480, 305, 4, 100, true)
	if s150 < 140 || s150 > 155 {
		t.Fatalf("480x305 (4 rows) expected ~150%% scale, got %d%%", s150)
	}
	check150 := computeLatencyOverlayLayout(480, 4, s150, defaultLatencyColumnMetrics(s150))
	if check150.contentHeight() > 305 {
		t.Fatalf("480x305 at %d%% overflows height: %d > 305", s150, check150.contentHeight())
	}

	// 拖拽放大 2 倍以上。
	s200 := computeResponsiveOverlayScale(680, 420, 4, 100, true)
	if s200 <= s150 || s200 < 195 {
		t.Fatalf("680x420 expected >195%% and > %d%%, got %d%%", s150, s200)
	}

	// 拖拽缩小到紧凑窗口：应平滑缩小到合法下限附近，仍不裁切 4 行内容。
	sSmall := computeResponsiveOverlayScale(210, 130, 4, 100, true)
	if sSmall < latencyOverlayMinScale || sSmall > 75 {
		t.Fatalf("210x130 (4 rows) expected compact scale in [%d, 75], got %d%%", latencyOverlayMinScale, sSmall)
	}
	checkSmall := computeLatencyOverlayLayout(210, 4, sSmall, defaultLatencyColumnMetrics(sSmall))
	if checkSmall.contentHeight() > 130 {
		t.Fatalf("210x130 at %d%% overflows height: %d > 130", sSmall, checkSmall.contentHeight())
	}

	// 仅横向拉宽不拉高：受高度约束，字号不盲目放大以免底部行被裁切。
	sWideOnly := computeResponsiveOverlayScale(640, 201, 4, 100, true)
	if sWideOnly > 105 {
		t.Fatalf("640x201 wide-only drag should stay bounded by height (~100%%), got %d%%", sWideOnly)
	}

	// 极大窗口应钳制到最大缩放上限。
	sMax := computeResponsiveOverlayScale(1920, 1200, 4, 100, true)
	if sMax != latencyOverlayMaxScale {
		t.Fatalf("1920x1200 expected clamped max scale %d%%, got %d%%", latencyOverlayMaxScale, sMax)
	}

	// 极小窗口应钳制到最小缩放下限。
	sMin := computeResponsiveOverlayScale(120, 60, 4, 100, true)
	if sMin != latencyOverlayMinScale {
		t.Fatalf("120x60 expected clamped min scale %d%%, got %d%%", latencyOverlayMinScale, sMin)
	}

	// 非手动拖拽模式下以 baseScale 为准。
	sAuto := computeResponsiveOverlayScale(600, 400, 4, 120, false)
	if sAuto != 120 {
		t.Fatalf("non-user-resized window should honor baseScale 120%%, got %d%%", sAuto)
	}
}

func TestLatencyOverlayLayoutNarrowAndLongNameNeverOverflows(t *testing.T) {
	for _, scale := range []int{60, 80, 100, 150, 220, 300} {
		metrics := defaultLatencyColumnMetrics(scale)
		// 模拟极长昵称（超出窗口宽度）
		metrics.nameWidth = 1200
		for _, width := range []int{190, 240, 300, 420, 680} {
			layout := computeLatencyOverlayLayout(width, 4, scale, metrics)
			innerLeft := layout.pad
			innerRight := width - layout.pad
			if innerRight < innerLeft {
				innerRight = innerLeft
			}
			if layout.slotX0 < innerLeft ||
				layout.slotX1 < layout.slotX0 ||
				layout.nameX0 < layout.slotX1 ||
				layout.nameX1 < layout.nameX0 ||
				layout.tagX0 < layout.nameX1 ||
				layout.tagX1 < layout.tagX0 ||
				layout.rttX0 < layout.tagX1 ||
				layout.rttX1 < layout.rttX0 ||
				layout.routeX0 < layout.rttX1 ||
				layout.routeX1 < layout.routeX0 ||
				layout.routeX1 > innerRight {
				t.Fatalf("scale=%d width=%d invalid column bounds: inner=[%d,%d] slot=[%d,%d] name=[%d,%d] tag=[%d,%d] rtt=[%d,%d] route=[%d,%d]",
					scale, width, innerLeft, innerRight,
					layout.slotX0, layout.slotX1, layout.nameX0, layout.nameX1,
					layout.tagX0, layout.tagX1, layout.rttX0, layout.rttX1,
					layout.routeX0, layout.routeX1)
			}
			if int(layout.pillRect.right) > innerRight || int(layout.titleRect.left) < innerLeft ||
				layout.titleRect.right > layout.pillRect.left {
				t.Fatalf("scale=%d width=%d title/pill overlap: title=[%d,%d] pill=[%d,%d]",
					scale, width, layout.titleRect.left, layout.titleRect.right,
					layout.pillRect.left, layout.pillRect.right)
			}
			// 延迟列与线路列在合理宽度下不能被长昵称挤没。
			if width >= 240 && scale <= 120 {
				if layout.rttX1-layout.rttX0 <= 0 || layout.routeX1-layout.routeX0 <= 0 {
					t.Fatalf("scale=%d width=%d rtt/route collapsed: rtt=[%d,%d] route=[%d,%d]",
						scale, width, layout.rttX0, layout.rttX1, layout.routeX0, layout.routeX1)
				}
			}
		}
	}
}

func TestLatencyFontSetLifecycle(t *testing.T) {
	var fs latencyFontSet
	defer fs.destroy()

	t1, r1, s1 := fs.ensure(13, 15, 13)
	if t1 == 0 || r1 == 0 || s1 == 0 {
		t.Fatalf("expected non-zero HFONT handles, got (%v, %v, %v)", t1, r1, s1)
	}
	// 相同字号应命中缓存，返回完全相同的句柄。
	t2, r2, s2 := fs.ensure(13, 15, 13)
	if t2 != t1 || r2 != r1 || s2 != s1 {
		t.Fatalf("expected cached HFONT reuse, got (%v,%v,%v) vs (%v,%v,%v)", t2, r2, s2, t1, r1, s1)
	}
	// 切换字号应重建句柄。
	t3, r3, s3 := fs.ensure(20, 23, 20)
	if t3 == 0 || r3 == 0 || s3 == 0 {
		t.Fatalf("expected non-zero resized HFONT handles, got (%v, %v, %v)", t3, r3, s3)
	}
	if fs.titleSize != 20 || fs.fontSize != 23 || fs.smallSize != 20 {
		t.Fatalf("font set metadata mismatch: %+v", fs)
	}
	fs.destroy()
	if fs.titleFont != 0 || fs.rowFont != 0 || fs.smallFont != 0 {
		t.Fatalf("destroy should zero all handles: %+v", fs)
	}
}

func TestLatencyOverlaySavedPlacementAndScaleNoOp(t *testing.T) {
	o := newLatencyOverlayWindow()
	o.applySaved(latencyOverlaySettings{X: 100, Y: 200, W: 520, H: 310})
	if !o.hasPlacement || !o.userResized || o.posW != 520 || o.posH != 310 {
		t.Fatalf("applySaved failed to preserve resized geometry: %+v", o)
	}
	// 页面 onMounted 传入相同 scale 时不应重置 userResized。
	o.setScale(100)
	if !o.userResized {
		t.Fatalf("setScale with unchanged value must not clear userResized")
	}
	// 窗口未开启时传入页面 localStorage 的 scale 也不应清掉已恢复的 placement。
	o.setScale(150)
	if !o.userResized || o.scale != 150 {
		t.Fatalf("setScale while closed should update scale without clearing saved placement: scale=%d userResized=%v", o.scale, o.userResized)
	}
}

func TestLatencyOverlayDisplayNameFallback(t *testing.T) {
	// 默认优先显示游戏内昵称（即使同时存在平台名或组合 Name）。
	if name, known := latencyOverlayDisplayName(LatencyPeer{
		InGameName:   "Gran",
		PlatformName: "SteamUser",
		Name:         "Gran（SteamUser）",
	}); name != "Gran" || !known {
		t.Fatalf("expected in-game name preferred, got (%q, %v)", name, known)
	}
	// 游戏内外同名时仍显示单个游戏内昵称。
	if name, known := latencyOverlayDisplayName(LatencyPeer{
		InGameName:   "苦瓜",
		PlatformName: "苦瓜",
		Name:         "苦瓜（苦瓜）",
	}); name != "苦瓜" || !known {
		t.Fatalf("expected single in-game name when identical, got (%q, %v)", name, known)
	}
	// 游戏内昵称未拿到时回退到平台昵称。
	if name, known := latencyOverlayDisplayName(LatencyPeer{
		PlatformName: "Chiyo",
		Name:         "Chiyo",
	}); name != "Chiyo" || !known {
		t.Fatalf("expected fallback to PlatformName, got (%q, %v)", name, known)
	}
	// 仅 Name 有值时回退到 Name。
	if name, known := latencyOverlayDisplayName(LatencyPeer{Name: "LegacyName"}); name != "LegacyName" || !known {
		t.Fatalf("expected fallback to Name, got (%q, %v)", name, known)
	}
	// 均为空时回退到“未识别”且 Known=false。
	if name, known := latencyOverlayDisplayName(LatencyPeer{}); name != "未识别" || known {
		t.Fatalf("expected unidentified fallback, got (%q, %v)", name, known)
	}
}

func TestLatencyOverlayBuildTextDrawsConnectingAndPlaceholder(t *testing.T) {
	rows := []latencyOverlayRow{
		{Slot: 0, Name: "Nex", Known: true, Tag: "房主", RTT: 45, Relay: false, State: "connected", Leader: true},
		{Slot: 1, Name: "Djeeta", Known: true, RTT: -1, Relay: false, State: "connecting"},
		{Slot: 2, Name: "Katalina", Known: true, RTT: 140, Relay: true, State: "connected"},
		{Slot: 3, Name: "苦瓜", Known: true, Tag: "我", RTT: -1, Relay: true, State: "connected", Local: true},
		{Slot: -1, Name: "等待进入房间…", Known: false, RTT: -1},
	}
	metrics := defaultLatencyColumnMetrics(100)
	layout := computeLatencyOverlayLayout(360, len(rows), 100, metrics)
	draws := buildLatencyTextDraws(layout, "GBFR 网络监控", "Asia · 45ms", "已连接", 0, rows, 1, 2, 3)

	var foundDirect, foundRelay, foundLocal, foundConnecting, foundPlaceholderDash bool
	for _, d := range draws {
		if int(d.rc.left) == layout.routeX0 && int(d.rc.right) == layout.routeX1 {
			switch d.text {
			case "直连":
				foundDirect = true
			case "中继":
				foundRelay = true
			case "本机":
				if d.r != latencyColSelfTag.r || d.g != latencyColSelfTag.g || d.b != latencyColSelfTag.b {
					t.Fatalf("local route should use self-tag color, got (%v,%v,%v)", d.r, d.g, d.b)
				}
				foundLocal = true
			case "连接中":
				foundConnecting = true
			case "—":
				foundPlaceholderDash = true
			}
		}
	}
	if !foundDirect || !foundRelay || !foundLocal || !foundConnecting || !foundPlaceholderDash {
		t.Fatalf("unexpected route labels: direct=%v relay=%v local=%v connecting=%v placeholderDash=%v",
			foundDirect, foundRelay, foundLocal, foundConnecting, foundPlaceholderDash)
	}
}

func TestLatencyOverlayDisconnectedStandalonePlaceholder(t *testing.T) {
	o := newLatencyOverlayWindow()
	o.setSnapshot(LatencySnapshot{OK: false})
	if o.subtitle != "请启动游戏并加入联机房间" {
		t.Fatalf("unexpected disconnected subtitle: %q", o.subtitle)
	}
	if len(o.rows) != 1 || o.rows[0].Name != "等待连接游戏…" || o.rows[0].Slot != -1 {
		t.Fatalf("unexpected disconnected placeholder row: %+v", o.rows)
	}
}
