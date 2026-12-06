//go:build windows

package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// 延迟悬浮窗：分层窗口 + 逐像素 alpha 自绘。
//
// 旧实现“看不见”的两个根因（这次都修掉了）：
//  1. 文字覆盖度取自像素的 alpha 字节。GDI 的 DrawText 在 32bpp DIB 上只写 RGB、
//     不写 alpha，于是覆盖度永远是 0 → 文字一个像素都没合成上去。
//     现在改用“白字画在黑底上，再拿亮度当覆盖度”。
//  2. 一旦逐像素 alpha 因为环境原因失效（远程桌面 / 某些显卡驱动 / 远程注入进程），
//     窗口就彻底不可见。现在第一帧 UpdateLayeredWindow 失败即永久退回
//     SetLayeredWindowAttributes 的整窗 alpha 模式，保证至少看得见。
const (
	latencyOverlayClassName = "GBFRLatencyOverlayWindow"

	wsExNoActivate = 0x08000000
	swpNoMove      = 0x0002
	swpNoZOrder    = 0x0004
	swpNoActivate  = 0x0010
	swpNoSize      = 0x0001

	dtLeft        = 0x0000
	dtRight       = 0x0002
	dtEndEllipsis = 0x8000
	dtNoPrefix    = 0x0800

	wmEraseBkgnd     = 0x0014
	wmGetMinMaxInfo  = 0x0024
	wmSize           = 0x0005
	wmSizing         = 0x0214
	wmMoving         = 0x0216
	wmEnterSizeMove  = 0x0231
	wmExitSizeMove   = 0x0232
	wmDpiChanged     = 0x02E0
	wmLatencyRefresh = 0x8001

	htLeft       = 10
	htRight      = 11
	htTop        = 12
	htTopLeft    = 13
	htTopRight   = 14
	htBottom     = 15
	htBottomLeft = 16

	latencyOverlayBaseFont   = 15
	latencyOverlayTitleFont  = 13
	latencyOverlayMinWidth   = 300
	latencyOverlayMinHeight  = 96
	latencyOverlayRefWidth   = 320
	latencyOverlayMinScale   = 60
	latencyOverlayMaxScale   = 300
	latencyOverlayMinTrackW  = 190
	latencyOverlayMinTrackH  = 76
	latencyOverlayMaxTrackW  = 1920
	latencyOverlayMaxTrackH  = 1200
	latencyOverlayPadding    = 12
	latencyOverlayResizeGrip = 18
	latencyOverlayEdgeBorder = 6

	ulwAlpha     = 0x00000002
	lwaAlpha     = 0x00000002
	acSrcOver    = 0x00
	acSrcAlpha   = 0x01
	dibRGBColors = 0
)

var (
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	procFrameRect         = user32.NewProc("FrameRect")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procGetDC             = user32.NewProc("GetDC")
	procReleaseDC         = user32.NewProc("ReleaseDC")
	procUpdateLayeredWin  = user32.NewProc("UpdateLayeredWindow")
	procCreateCompatDC    = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC          = gdi32.NewProc("DeleteDC")
	procCreateDIBSection  = gdi32.NewProc("CreateDIBSection")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	procWindowFromPoint   = user32.NewProc("WindowFromPoint")
	procIsWindowVisible   = user32.NewProc("IsWindowVisible")
	procMonitorFromPoint  = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
	procGetCursorPos      = user32.NewProc("GetCursorPos")
	procGetTextExtentPoin = gdi32.NewProc("GetTextExtentPoint32W")
	procGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
)

type minMaxInfo struct {
	ptReserved     point
	ptMaxSize      point
	ptMaxPosition  point
	ptMinTrackSize point
	ptMaxTrackSize point
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

type sizeT struct {
	cx int32
	cy int32
}

type blendFunction struct {
	blendOp             byte
	blendFlags          byte
	sourceConstantAlpha byte
	alphaFormat         byte
}

type monitorInfo struct {
	cbSize    uint32
	rcMonitor rect
	rcWork    rect
	dwFlags   uint32
}

// latencyOverlayRow 是悬浮窗里的一行。
type latencyOverlayRow struct {
	Slot   int
	Name   string
	Known  bool
	Tag    string
	RTT    int
	Relay  bool
	State  string
	Local  bool
	Leader bool
}

// latencyTextDraw 是一次文字绘制（先画到遮罩 DIB，再按亮度合成）。
type latencyTextDraw struct {
	text  string
	rc    rect
	r     float64
	g     float64
	b     float64
	alpha float64
	font  uintptr
	align uint32
}

// latencyFontSet 缓存当前字号对应的 GDI HFONT（仅由悬浮窗 UI 线程持有与销毁），
// 拖拽缩放尺寸变化时立即释放旧句柄并创建新句柄，避免每帧重复创建和句柄泄漏。
type latencyFontSet struct {
	titleSize int
	fontSize  int
	smallSize int
	titleFont uintptr
	rowFont   uintptr
	smallFont uintptr
}

func createLatencyFont(pixelHeight int, weight uintptr, face string) uintptr {
	if pixelHeight < 6 {
		pixelHeight = 6
	}
	fontName, _ := syscall.UTF16PtrFromString(face)
	hfont, _, _ := procCreateFontW.Call(
		uintptr(-pixelHeight), 0, 0, 0, weight, 0, 0, 0, 0,
		outDefaultPrec, clipDefaultPrec, cleartypeQuality, ffDontCare,
		uintptr(unsafe.Pointer(fontName)),
	)
	return hfont
}

func (f *latencyFontSet) ensure(titleSize, fontSize, smallSize int) (uintptr, uintptr, uintptr) {
	if f.titleSize == titleSize && f.fontSize == fontSize && f.smallSize == smallSize &&
		f.titleFont != 0 && f.rowFont != 0 && f.smallFont != 0 {
		return f.titleFont, f.rowFont, f.smallFont
	}
	newTitle := createLatencyFont(titleSize, fwBold, "Microsoft YaHei UI")
	newRow := createLatencyFont(fontSize, 400, "Microsoft YaHei UI")
	newSmall := createLatencyFont(smallSize, 400, "Segoe UI")
	if newTitle == 0 || newRow == 0 || newSmall == 0 {
		if newTitle != 0 {
			procDeleteObject.Call(newTitle)
		}
		if newRow != 0 {
			procDeleteObject.Call(newRow)
		}
		if newSmall != 0 {
			procDeleteObject.Call(newSmall)
		}
		return f.titleFont, f.rowFont, f.smallFont
	}
	f.destroy()
	f.titleSize = titleSize
	f.fontSize = fontSize
	f.smallSize = smallSize
	f.titleFont = newTitle
	f.rowFont = newRow
	f.smallFont = newSmall
	return f.titleFont, f.rowFont, f.smallFont
}

func (f *latencyFontSet) destroy() {
	if f.titleFont != 0 {
		procDeleteObject.Call(f.titleFont)
		f.titleFont = 0
	}
	if f.rowFont != 0 {
		procDeleteObject.Call(f.rowFont)
		f.rowFont = 0
	}
	if f.smallFont != 0 {
		procDeleteObject.Call(f.smallFont)
		f.smallFont = 0
	}
	f.titleSize = 0
	f.fontSize = 0
	f.smallSize = 0
}

type latencyOverlayWindow struct {
	mu             sync.Mutex
	hwnd           syscall.Handle
	rows           []latencyOverlayRow
	title          string
	subtitle       string
	status         string
	statusKind     int // 0 = 已连接, 1 = 连接中/警告, 2 = 未连接
	scale          int
	effectiveScale int
	bgOpacity      int
	textOpacity    int
	layoutKey      string
	needsResize    bool
	userResized    bool
	inSizeMove     bool
	dragStartW     int
	dragStartH     int
	useClassic     bool
	paintCount     int
	hasPlacement   bool
	posX, posY     int
	posW, posH     int
	onPlacement    func(x, y, width, height int)
	ready          chan error

	// fonts 仅由悬浮窗 UI 线程读写，退出时在 WM_DESTROY 释放。
	fonts latencyFontSet
}

func latencyOverlayLog(format string, args ...any) {
	path := filepath.Join(os.TempDir(), "gbfr-latency-overlay.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "[%s] ", time.Now().Format("15:04:05.000"))
	fmt.Fprintf(file, format, args...)
	fmt.Fprintln(file)
}

var activeLatencyOverlay *latencyOverlayWindow
var latencyOverlayProc = syscall.NewCallback(latencyOverlayWndProc)

func newLatencyOverlayWindow() *latencyOverlayWindow {
	return &latencyOverlayWindow{
		scale:          100,
		effectiveScale: 100,
		bgOpacity:      62,
		textOpacity:    100,
		title:          "GBFR 网络监控",
		status:         "未连接",
	}
}

// applySaved 恢复上次保存的位置与大小（缩放/透明度由页面 localStorage 决定）。
func (o *latencyOverlayWindow) applySaved(settings latencyOverlaySettings) {
	o.mu.Lock()
	if settings.W >= latencyOverlayMinTrackW && settings.H >= latencyOverlayMinTrackH {
		o.hasPlacement = true
		o.userResized = true
		o.posX, o.posY, o.posW, o.posH = settings.X, settings.Y, settings.W, settings.H
	}
	o.mu.Unlock()
}

func (o *latencyOverlayWindow) scaleValue() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.scale
}

func (o *latencyOverlayWindow) opacityValue() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.bgOpacity
}

func (o *latencyOverlayWindow) textOpacityValue() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.textOpacity
}

func (o *latencyOverlayWindow) start() error {
	o.mu.Lock()
	if o.hwnd != 0 {
		o.mu.Unlock()
		return nil
	}
	o.ready = make(chan error, 1)
	activeLatencyOverlay = o
	o.mu.Unlock()

	go o.run()
	return <-o.ready
}

func (o *latencyOverlayWindow) stop() {
	o.mu.Lock()
	hwnd := o.hwnd
	o.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
	}
}

func (o *latencyOverlayWindow) setScale(percent int) {
	if percent < 80 {
		percent = 80
	}
	if percent > 250 {
		percent = 250
	}
	o.mu.Lock()
	if o.scale == percent {
		o.mu.Unlock()
		return
	}
	o.scale = percent
	hwnd := o.hwnd
	if hwnd != 0 {
		// 用户在悬浮窗开启状态下主动拖滑块时，恢复按滑块比例自动适配尺寸。
		o.userResized = false
		o.layoutKey = ""
		o.needsResize = true
	}
	o.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(uintptr(hwnd), wmLatencyRefresh, 0, 0)
	}
}

// setOpacity 调整背景不透明度。
func (o *latencyOverlayWindow) setOpacity(percent int) {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	o.mu.Lock()
	o.bgOpacity = percent
	hwnd := o.hwnd
	o.mu.Unlock()
	if hwnd != 0 {
		procInvalidateRect.Call(uintptr(hwnd), 0, 0)
	}
}

// setTextOpacity 调整文字不透明度（与背景互不影响）。
func (o *latencyOverlayWindow) setTextOpacity(percent int) {
	if percent < 10 {
		percent = 10
	}
	if percent > 100 {
		percent = 100
	}
	o.mu.Lock()
	o.textOpacity = percent
	hwnd := o.hwnd
	o.mu.Unlock()
	if hwnd != 0 {
		procInvalidateRect.Call(uintptr(hwnd), 0, 0)
	}
}

// resetPosition 回到鼠标所在显示器的右上角。
func (o *latencyOverlayWindow) resetPosition() {
	o.mu.Lock()
	hwnd := o.hwnd
	o.mu.Unlock()
	if hwnd == 0 {
		return
	}
	var rc rect
	procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)))
	width, height := int(rc.right-rc.left), int(rc.bottom-rc.top)
	x, y := latencyOverlayDefaultPosition(width, height)
	procSetWindowPos.Call(uintptr(hwnd), 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoZOrder|swpNoActivate)
	o.reportPlacement()
}

// latencyOverlayDefaultPosition 计算“鼠标所在显示器”的右上角位置（多屏安全）。
func latencyOverlayDefaultPosition(width, height int) (int, int) {
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(uint32(cursor.x))|uintptr(uint32(cursor.y))<<32, 2 /* MONITOR_DEFAULTTONEAREST */)
	info := monitorInfo{cbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	if monitor != 0 {
		procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	}
	work := info.rcWork
	if work.right <= work.left || work.bottom <= work.top {
		screenW, _, _ := procGetSystemMetrics.Call(0)
		work = rect{left: 0, top: 0, right: int32(screenW), bottom: 1080}
	}
	x := int(work.right) - width - 24
	if x < int(work.left)+8 {
		x = int(work.left) + 8
	}
	y := int(work.top) + 24
	if y+height > int(work.bottom)-8 {
		y = int(work.bottom) - height - 8
	}
	return x, y
}

// latencyOverlayDisplayName 决定悬浮窗默认显示的玩家昵称：
// 优先显示游戏内昵称，未拿到时依次回退到平台昵称、展示名，仍不可识别时显示“未识别”。
func latencyOverlayDisplayName(player LatencyPeer) (string, bool) {
	if name := strings.TrimSpace(player.InGameName); name != "" {
		return name, true
	}
	if name := strings.TrimSpace(player.PlatformName); name != "" {
		return name, true
	}
	if name := strings.TrimSpace(player.Name); name != "" {
		return name, true
	}
	return "未识别", false
}

// setSnapshot 把快照转换成悬浮窗内容。
func (o *latencyOverlayWindow) setSnapshot(snapshot LatencySnapshot) {
	rows := make([]latencyOverlayRow, 0, len(snapshot.Players)+1)
	subtitle := ""
	status := "未连接"
	statusKind := 2

	switch {
	case !snapshot.OK:
		status = "未连接"
		statusKind = 2
		subtitle = "请加载 Lobby Browser 插件并加入房间"
		rows = append(rows, latencyOverlayRow{Slot: -1, Name: "等待游戏内桥…", RTT: -1})
	case !snapshot.InParty:
		status = "未在房间"
		statusKind = 1
		subtitle = "加入自由大厅或任务房间后显示延迟"
		rows = append(rows, latencyOverlayRow{Slot: -1, Name: "等待进入房间…", RTT: -1})
	case snapshot.ConnectionState == "connecting":
		status = "连接中"
		statusKind = 1
	default:
		status = "已连接"
		statusKind = 0
	}

	if snapshot.OK && snapshot.InParty {
		relay := "—"
		if snapshot.RelayRTTMs >= 0 {
			relay = strconv.Itoa(snapshot.RelayRTTMs) + "ms"
		}
		region := snapshot.Region
		if region == "" {
			region = "未知区域"
		}
		subtitle = region + " · 中继 " + relay + " · " + strconv.Itoa(snapshot.PlayerCount) + " 人"
		for _, player := range snapshot.Players {
			name, known := latencyOverlayDisplayName(player)
			tag := ""
			switch {
			case player.Leader && player.Local:
				tag = "房主·我"
			case player.Leader:
				tag = "房主"
			case player.Local:
				tag = "我"
			}
			rows = append(rows, latencyOverlayRow{
				Slot:   player.Slot,
				Name:   name,
				Known:  known,
				Tag:    tag,
				RTT:    player.RTTMs,
				Relay:  player.Relay,
				State:  player.State,
				Local:  player.Local,
				Leader: player.Leader,
			})
		}
	}

	maxNameRunes := 0
	for _, row := range rows {
		if n := len([]rune(row.Name)); n > maxNameRunes {
			maxNameRunes = n
		}
	}

	o.mu.Lock()
	layoutKey := fmt.Sprintf("%d|%d|%d", len(rows), o.scale, maxNameRunes)
	o.rows = rows
	o.subtitle = subtitle
	o.status = status
	o.statusKind = statusKind
	changed := layoutKey != o.layoutKey
	o.layoutKey = layoutKey
	if changed && !o.userResized {
		o.needsResize = true
	}
	hwnd := o.hwnd
	o.mu.Unlock()

	if hwnd == 0 {
		return
	}
	procPostMessageW.Call(uintptr(hwnd), wmLatencyRefresh, 0, 0)
}

func clampLatencyScale(scale int) int {
	if scale < latencyOverlayMinScale {
		return latencyOverlayMinScale
	}
	if scale > latencyOverlayMaxScale {
		return latencyOverlayMaxScale
	}
	return scale
}

func scaledPx(base, scale, minVal int) int {
	v := (base*scale + 50) / 100
	if v < minVal {
		return minVal
	}
	return v
}

func latencyOverlaySmallFontSize(fontSize int) int {
	small := (fontSize*85 + 50) / 100
	if small < 8 {
		small = 8
	}
	if fontSize > 8 && small >= fontSize {
		small = fontSize - 1
	}
	return small
}

func latencyOverlayColGap(scale int) int {
	return scaledPx(5, scale, 3)
}

func latencyOverlayMetrics(scale int) (fontSize, titleSize, rowHeight, pad int) {
	scale = clampLatencyScale(scale)
	fontSize = latencyOverlayBaseFont * scale / 100
	if fontSize < 9 {
		fontSize = 9
	}
	titleSize = latencyOverlayTitleFont * scale / 100
	if titleSize < 9 {
		titleSize = 9
	}
	rowExtra := 7 * scale / 100
	if rowExtra < 4 {
		rowExtra = 4
	}
	rowHeight = fontSize + rowExtra
	pad = latencyOverlayPadding * scale / 100
	if pad < 6 {
		pad = 6
	}
	return
}

func defaultLatencyColumnMetrics(scale int) latencyColumnMetrics {
	fontSize, _, _, pad := latencyOverlayMetrics(scale)
	return latencyColumnMetrics{
		slotWidth:  int(float64(fontSize)*1.4) + pad/2,
		nameWidth:  int(float64(fontSize) * 6),
		tagWidth:   int(float64(fontSize) * 3.2),
		rttWidth:   int(float64(fontSize) * 4.0),
		routeWidth: int(float64(fontSize) * 2.6),
		pillWidth:  int(float64(fontSize)*4.0) + pad,
	}
}

// latencyColumnMetrics 是按实测文字宽度算出来的列宽，保证中英文/缩放下都不挤。
type latencyColumnMetrics struct {
	slotWidth  int
	nameWidth  int
	tagWidth   int
	rttWidth   int
	routeWidth int
	pillWidth  int
}

// latencyMeasureText 用指定字体量一段文字的宽度。
func latencyMeasureText(dc, font uintptr, text string) int {
	if text == "" {
		return 0
	}
	previous, _, _ := procSelectObject.Call(dc, font)
	defer procSelectObject.Call(dc, previous)
	units := utf16.Encode([]rune(text))
	if len(units) == 0 {
		return 0
	}
	var size sizeT
	procGetTextExtentPoin.Call(dc, uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)), uintptr(unsafe.Pointer(&size)))
	if size.cx < 0 {
		return 0
	}
	return int(size.cx)
}

// measureLatencyColumnsWithFonts 使用已有 DC 与字体句柄量出各列宽度，避免每帧重复创建字体。
func measureLatencyColumnsWithFonts(dc, rowFont, smallFont uintptr, rows []latencyOverlayRow, status string, scale int) latencyColumnMetrics {
	fontSize, _, _, pad := latencyOverlayMetrics(scale)
	metrics := defaultLatencyColumnMetrics(scale)
	if dc == 0 || rowFont == 0 || smallFont == 0 {
		return metrics
	}

	slotW := latencyMeasureText(dc, rowFont, "8")
	if headerWidth := latencyMeasureText(dc, smallFont, "槽位"); headerWidth > slotW {
		slotW = headerWidth
	}
	if slotW < int(float64(fontSize)*1.2) {
		slotW = int(float64(fontSize) * 1.2)
	}
	metrics.slotWidth = slotW + pad/2
	pillW := latencyMeasureText(dc, smallFont, "未在房间")
	if pillW < int(float64(fontSize)*2.6) {
		pillW = int(float64(fontSize) * 2.6)
	}
	if statusW := latencyMeasureText(dc, smallFont, status); statusW > pillW {
		pillW = statusW
	}
	metrics.pillWidth = pillW + pad
	rttW := latencyMeasureText(dc, rowFont, "8888ms")
	if rttW < int(float64(fontSize)*3.6) {
		rttW = int(float64(fontSize) * 3.6)
	}
	metrics.rttWidth = rttW
	routeW := 0
	for _, sample := range []string{"中继", "直连", "本机", "连接中"} {
		if w := latencyMeasureText(dc, smallFont, sample); w > routeW {
			routeW = w
		}
	}
	if routeW < int(float64(fontSize)*2.4) {
		routeW = int(float64(fontSize) * 2.4)
	}
	metrics.routeWidth = routeW
	tagW := latencyMeasureText(dc, smallFont, "房主·我")
	if tagW < int(float64(fontSize)*2.4) {
		tagW = int(float64(fontSize) * 2.4)
	}
	metrics.tagWidth = tagW
	nameW := 0
	for _, row := range rows {
		if width := latencyMeasureText(dc, rowFont, row.Name); width > nameW {
			nameW = width
		}
	}
	minNameW := int(float64(fontSize) * 4)
	if nameW < minNameW {
		nameW = minNameW
	}
	metrics.nameWidth = nameW
	return metrics
}

// measureLatencyColumns 依据行内容量出每列宽度。
func measureLatencyColumns(rows []latencyOverlayRow, status string, scale int) latencyColumnMetrics {
	fontSize, _, _, _ := latencyOverlayMetrics(scale)
	smallSize := latencyOverlaySmallFontSize(fontSize)
	metrics := defaultLatencyColumnMetrics(scale)
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return metrics
	}
	defer procReleaseDC.Call(0, screenDC)
	rowFont := createLatencyFont(fontSize, 400, "Microsoft YaHei UI")
	if rowFont != 0 {
		defer procDeleteObject.Call(rowFont)
	}
	smallFont := createLatencyFont(smallSize, 400, "Segoe UI")
	if smallFont != 0 {
		defer procDeleteObject.Call(smallFont)
	}
	if rowFont == 0 || smallFont == 0 {
		return metrics
	}
	return measureLatencyColumnsWithFonts(screenDC, rowFont, smallFont, rows, status, scale)
}

// latencyOverlayLayout 是纯计算出来的排版，便于单元测试。
type latencyOverlayLayout struct {
	width     int
	scale     int
	fontSize  int
	titleSize int
	smallSize int
	rowHeight int
	pad       int
	radius    int

	titleRect rect
	pillRect  rect
	subRect   rect
	headRect  rect
	rowsTop   int
	rowsRect  rect
	gripRect  rect
	totalW    int

	slotX0, slotX1   int
	nameX0, nameX1   int
	tagX0, tagX1     int
	rttX0, rttX1     int
	routeX0, routeX1 int
}

// latencyOverlayIdealWidth 返回内容不挤压所需的最小宽度。
func latencyOverlayIdealWidth(metrics latencyColumnMetrics, scale int) int {
	scale = clampLatencyScale(scale)
	_, _, _, pad := latencyOverlayMetrics(scale)
	gap := latencyOverlayColGap(scale)
	width := pad*2 + metrics.slotWidth + metrics.nameWidth + metrics.tagWidth + metrics.rttWidth + metrics.routeWidth + gap*4
	minWidth := latencyOverlayMinWidth * scale / 100
	if width < minWidth {
		width = minWidth
	}
	return width
}

// computeResponsiveOverlayScale 按窗口实际宽高和行数动态计算自适应缩放百分比。
// 当用户手动拖拽调整窗口大小（userResized=true）时，按宽高双向约束取较小比例并严格保证不纵向裁切；
// 未手动拖拽时以 baseScale 为目标，但仍保证不会超出当前窗口边界。
func computeResponsiveOverlayScale(width, height, rowCount, baseScale int, userResized bool) int {
	if width <= 0 || height <= 0 {
		return clampLatencyScale(baseScale)
	}
	effectiveRows := rowCount
	if effectiveRows < 1 {
		effectiveRows = 1
	}
	refLayout := computeLatencyOverlayLayout(latencyOverlayRefWidth, effectiveRows, 100, defaultLatencyColumnMetrics(100))
	refH := refLayout.contentHeight()
	if refH < 1 {
		refH = latencyOverlayMinHeight
	}
	scaleW := width * 100 / latencyOverlayRefWidth
	scaleH := height * 100 / refH
	fitScale := scaleW
	if scaleH < fitScale {
		fitScale = scaleH
	}
	fitScale = clampLatencyScale(fitScale)

	target := fitScale
	if !userResized {
		target = clampLatencyScale(baseScale)
		if fitScale < target {
			target = fitScale
		}
	}
	// 二次校验：避免整数舍入导致最后一行被裁切，必要时微调 1~2%。
	for target > latencyOverlayMinScale {
		check := computeLatencyOverlayLayout(width, effectiveRows, target, defaultLatencyColumnMetrics(target))
		if check.contentHeight() <= height {
			break
		}
		target--
	}
	return clampLatencyScale(target)
}

func computeLatencyOverlayLayout(width, rowCount, scale int, metrics latencyColumnMetrics) latencyOverlayLayout {
	scale = clampLatencyScale(scale)
	fontSize, titleSize, rowHeight, pad := latencyOverlayMetrics(scale)
	smallSize := latencyOverlaySmallFontSize(fontSize)
	gap := latencyOverlayColGap(scale)
	layout := latencyOverlayLayout{
		width:     width,
		scale:     scale,
		fontSize:  fontSize,
		titleSize: titleSize,
		smallSize: smallSize,
		rowHeight: rowHeight,
		pad:       pad,
		radius:    scaledPx(12, scale, 6),
	}
	innerLeft := pad
	innerRight := width - pad
	if innerRight < innerLeft {
		innerRight = innerLeft
	}
	avail := innerRight - innerLeft

	pillW := metrics.pillWidth
	if pillW <= 0 {
		pillW = latencyMeasureTextFallback(scale, fontSize)
	}
	if maxPill := avail / 2; maxPill > 0 && pillW > maxPill {
		pillW = maxPill
	}
	pillH := titleSize + 2*pad/3
	titleTop := pad - pad/4
	layout.pillRect = rect{
		left:   int32(innerRight - pillW),
		top:    int32(titleTop),
		right:  int32(innerRight),
		bottom: int32(titleTop + pillH),
	}
	titleRight := innerRight - pillW - pad/2
	if titleRight < innerLeft {
		titleRight = innerLeft
	}
	layout.titleRect = rect{
		left:   int32(innerLeft),
		top:    int32(titleTop),
		right:  int32(titleRight),
		bottom: int32(titleTop + pillH),
	}
	subGap := scaledPx(4, scale, 2)
	subPad := scaledPx(4, scale, 2)
	subTop := int(layout.titleRect.bottom) + subGap
	layout.subRect = rect{
		left:   int32(innerLeft),
		top:    int32(subTop),
		right:  int32(innerRight),
		bottom: int32(subTop + fontSize + subPad),
	}
	headTop := int(layout.subRect.bottom) + pad/2
	layout.headRect = rect{
		left:   int32(innerLeft),
		top:    int32(headTop),
		right:  int32(innerRight),
		bottom: int32(headTop + rowHeight),
	}
	layout.rowsTop = int(layout.headRect.bottom) + scaledPx(2, scale, 1)

	slotW := metrics.slotWidth
	tagW := metrics.tagWidth
	rttW := metrics.rttWidth
	routeW := metrics.routeWidth
	colGap := gap

	minNameW := int(float64(fontSize) * 3)
	if metrics.nameWidth > 0 && metrics.nameWidth < minNameW {
		minNameW = metrics.nameWidth
	}
	if minNameW < 16 {
		minNameW = 16
	}

	fixedNeeded := slotW + tagW + rttW + routeW + colGap*4
	if avail < fixedNeeded+minNameW && avail > 0 {
		// 窗口偏窄时优先压缩列间距与身份标签，保证延迟/线路列永不溢出，名字列以省略号优雅截断。
		if colGap > 2 {
			colGap = 2
		}
		fixedNeeded = slotW + tagW + rttW + routeW + colGap*4
		if avail < fixedNeeded+minNameW {
			deficit := fixedNeeded + minNameW - avail
			if tagW > 0 {
				cut := deficit
				if cut > tagW {
					cut = tagW
				}
				tagW -= cut
				deficit -= cut
			}
			if deficit > 0 {
				// 极端窄窗：按比例缩放固定列，同时给名字列保留至少 25% 宽度。
				targetName := avail / 4
				if targetName < 12 {
					targetName = 12
				}
				if targetName > avail {
					targetName = avail
				}
				rem := avail - targetName - colGap*4
				if rem < 0 {
					colGap = 0
					rem = avail - targetName
				}
				sumFixed := slotW + tagW + rttW + routeW
				if sumFixed > 0 && rem >= 0 {
					slotW = slotW * rem / sumFixed
					tagW = tagW * rem / sumFixed
					rttW = rttW * rem / sumFixed
					routeW = rem - slotW - tagW - rttW
					if routeW < 0 {
						routeW = 0
					}
				}
			}
		}
	}

	// 左锚槽位列，右锚标签/延迟/线路列，中间弹性宽度全给玩家名字列（超长自动 DT_END_ELLIPSIS）。
	layout.slotX0 = innerLeft
	layout.slotX1 = layout.slotX0 + slotW
	if layout.slotX1 > innerRight {
		layout.slotX1 = innerRight
	}
	layout.routeX1 = innerRight
	layout.routeX0 = layout.routeX1 - routeW
	if layout.routeX0 < layout.slotX1 {
		layout.routeX0 = layout.slotX1
	}
	layout.rttX1 = layout.routeX0 - colGap
	if layout.rttX1 < layout.slotX1 {
		layout.rttX1 = layout.slotX1
	}
	layout.rttX0 = layout.rttX1 - rttW
	if layout.rttX0 < layout.slotX1 {
		layout.rttX0 = layout.slotX1
	}
	layout.tagX1 = layout.rttX0 - colGap
	if layout.tagX1 < layout.slotX1 {
		layout.tagX1 = layout.slotX1
	}
	layout.tagX0 = layout.tagX1 - tagW
	if layout.tagX0 < layout.slotX1 {
		layout.tagX0 = layout.slotX1
	}
	layout.nameX0 = layout.slotX1 + colGap
	layout.nameX1 = layout.tagX0 - colGap
	if layout.nameX0 > layout.tagX0 {
		layout.nameX0 = layout.tagX0
	}
	if layout.nameX1 < layout.nameX0 {
		layout.nameX1 = layout.nameX0
	}
	layout.totalW = layout.routeX1 + pad

	rowsBottom := layout.rowsTop + rowCount*rowHeight
	layout.rowsRect = rect{
		left:   int32(innerLeft),
		top:    int32(layout.rowsTop),
		right:  int32(innerRight),
		bottom: int32(rowsBottom),
	}
	grip := scaledPx(latencyOverlayResizeGrip, scale, 10)
	layout.gripRect = rect{
		left:   int32(width - grip),
		top:    int32(rowsBottom),
		right:  int32(width),
		bottom: int32(rowsBottom + grip),
	}
	return layout
}

// latencyMeasureTextFallback 是状态胶囊的估算宽度（量字需要 DC，这里只要够放）。
func latencyMeasureTextFallback(scale, fontSize int) int {
	width := int(float64(fontSize) * 4.2)
	minW := scaledPx(60, scale, 36)
	if width < minW {
		width = minW
	}
	return width
}

func (layout latencyOverlayLayout) contentHeight() int {
	return int(layout.gripRect.bottom) + layout.pad
}

// latencyOverlayDpiAdjustedScale 把逻辑缩放百分比按窗口当前 DPI 折算为物理像素缩放。
func latencyOverlayDpiAdjustedScale(hwnd syscall.Handle, scale int) int {
	if hwnd == 0 || procGetDpiForWindow.Find() != nil {
		return clampLatencyScale(scale)
	}
	dpi, _, _ := procGetDpiForWindow.Call(uintptr(hwnd))
	if dpi < 72 || dpi > 480 {
		return clampLatencyScale(scale)
	}
	return clampLatencyScale(scale * int(dpi) / 96)
}

func (o *latencyOverlayWindow) resizeToContent(hwnd syscall.Handle) {
	o.mu.Lock()
	rows := append([]latencyOverlayRow(nil), o.rows...)
	status := o.status
	baseScale := o.scale
	o.needsResize = false
	o.mu.Unlock()

	scale := latencyOverlayDpiAdjustedScale(hwnd, baseScale)
	rowCount := len(rows)
	if rowCount < 1 {
		rowCount = 1
	}
	metrics := measureLatencyColumns(rows, status, scale)
	layout := computeLatencyOverlayLayout(latencyOverlayMinWidth*scale/100, rowCount, scale, metrics)
	height := layout.contentHeight()
	minHeight := latencyOverlayMinHeight * scale / 100
	if height < minHeight {
		height = minHeight
	}
	idealWidth := latencyOverlayIdealWidth(metrics, scale)
	width := idealWidth
	minWidth := latencyOverlayMinWidth * scale / 100
	if width < minWidth {
		width = minWidth
	}
	if width > latencyOverlayMaxTrackW {
		width = latencyOverlayMaxTrackW
	}
	if height > latencyOverlayMaxTrackH {
		height = latencyOverlayMaxTrackH
	}
	procSetWindowPos.Call(uintptr(hwnd), 0, 0, 0, uintptr(width), uintptr(height),
		swpNoMove|swpNoZOrder|swpNoActivate)
}

func (o *latencyOverlayWindow) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	className, _ := syscall.UTF16PtrFromString(latencyOverlayClassName)
	instance, _, _ := procGetModuleHandleW.Call(0)
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   latencyOverlayProc,
		hInstance:     syscall.Handle(instance),
		lpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	o.mu.Lock()
	scale := o.scale
	hasPlacement := o.hasPlacement
	posX, posY, posW, posH := o.posX, o.posY, o.posW, o.posH
	o.mu.Unlock()

	width := latencyOverlayMinWidth * scale / 100
	height := latencyOverlayMinHeight * scale / 100
	if hasPlacement && posW >= latencyOverlayMinTrackW && posH >= latencyOverlayMinTrackH {
		width, height = posW, posH
	}
	x, y := latencyOverlayDefaultPosition(width, height)
	if hasPlacement {
		x, y = posX, posY
	}

	hwnd, _, err := procCreateWindowExW.Call(
		wsExLayered|wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		wsPopup,
		uintptr(x), uintptr(y),
		uintptr(width), uintptr(height),
		0, 0, instance, 0,
	)
	if hwnd == 0 {
		latencyOverlayLog("create failed: %v", err)
		o.ready <- fmt.Errorf("创建延迟悬浮窗失败: %w", err)
		return
	}
	latencyOverlayLog("created hwnd=0x%x pos=(%d,%d) size=%dx%d scale=%d bg=%d text=%d",
		hwnd, x, y, width, height, scale, o.bgOpacity, o.textOpacity)

	o.mu.Lock()
	o.hwnd = syscall.Handle(hwnd)
	o.layoutKey = ""
	if !o.userResized {
		o.needsResize = true
	}
	o.mu.Unlock()
	o.ready <- nil

	if !hasPlacement {
		o.resizeToContent(syscall.Handle(hwnd))
	}

	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)
	visRet, _, _ := procIsWindowVisible.Call(hwnd)
	latencyOverlayLog("shown: visible=%d", visRet)

	var msg [7]uintptr
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg[0])))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg[0])))
	}
}

func latencyOverlayWndProc(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmGetMinMaxInfo:
		if lParam != 0 {
			mmi := (*minMaxInfo)(unsafe.Pointer(lParam))
			mmi.ptMinTrackSize = point{x: latencyOverlayMinTrackW, y: latencyOverlayMinTrackH}
			mmi.ptMaxTrackSize = point{x: latencyOverlayMaxTrackW, y: latencyOverlayMaxTrackH}
		}
		return 0
	case wmNcHitTest:
		var pt point
		pt.x = int32(int16(lParam & 0xFFFF))
		pt.y = int32(int16((lParam >> 16) & 0xFFFF))
		procScreenToClient.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&pt)))
		var rc rect
		procGetClientRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)))
		grip := int32(latencyOverlayResizeGrip)
		edge := int32(latencyOverlayEdgeBorder)
		if activeLatencyOverlay != nil {
			grip = activeLatencyOverlay.gripSize()
			edge = activeLatencyOverlay.edgeBorderSize()
		}
		if rc.right-pt.x <= grip && rc.bottom-pt.y <= grip {
			return htBottomRight
		}
		onLeft := pt.x < edge
		onRight := rc.right-pt.x <= edge
		onTop := pt.y < edge
		onBottom := rc.bottom-pt.y <= edge
		switch {
		case onTop && onLeft:
			return htTopLeft
		case onTop && onRight:
			return htTopRight
		case onBottom && onLeft:
			return htBottomLeft
		case onBottom && onRight:
			return htBottomRight
		case onLeft:
			return htLeft
		case onRight:
			return htRight
		case onTop:
			return htTop
		case onBottom:
			return htBottom
		}
		return htCaption
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		paintLatencyOverlay(hwnd)
		return 0
	case wmEnterSizeMove:
		if activeLatencyOverlay != nil {
			var rc rect
			procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)))
			activeLatencyOverlay.mu.Lock()
			activeLatencyOverlay.inSizeMove = true
			activeLatencyOverlay.dragStartW = int(rc.right - rc.left)
			activeLatencyOverlay.dragStartH = int(rc.bottom - rc.top)
			activeLatencyOverlay.mu.Unlock()
		}
		return 0
	case wmSizing:
		if activeLatencyOverlay != nil {
			activeLatencyOverlay.mu.Lock()
			activeLatencyOverlay.userResized = true
			activeLatencyOverlay.needsResize = false
			activeLatencyOverlay.mu.Unlock()
		}
		return 1
	case wmSize:
		w := int(lParam & 0xFFFF)
		h := int((lParam >> 16) & 0xFFFF)
		if w == 0 || h == 0 {
			return 0
		}
		if activeLatencyOverlay != nil {
			activeLatencyOverlay.mu.Lock()
			if activeLatencyOverlay.inSizeMove && (w != activeLatencyOverlay.dragStartW || h != activeLatencyOverlay.dragStartH) {
				activeLatencyOverlay.userResized = true
				activeLatencyOverlay.needsResize = false
			}
			activeLatencyOverlay.mu.Unlock()
		}
		procInvalidateRect.Call(uintptr(hwnd), 0, 0)
		procUpdateWindow.Call(uintptr(hwnd))
		return 0
	case wmExitSizeMove:
		if activeLatencyOverlay != nil {
			activeLatencyOverlay.mu.Lock()
			activeLatencyOverlay.inSizeMove = false
			activeLatencyOverlay.mu.Unlock()
			activeLatencyOverlay.reportPlacement()
		}
		return 0
	case wmDpiChanged:
		if lParam != 0 {
			suggested := (*rect)(unsafe.Pointer(lParam))
			w := int(suggested.right - suggested.left)
			h := int(suggested.bottom - suggested.top)
			if w >= latencyOverlayMinTrackW && h >= latencyOverlayMinTrackH {
				procSetWindowPos.Call(uintptr(hwnd), 0, uintptr(suggested.left), uintptr(suggested.top),
					uintptr(w), uintptr(h), swpNoZOrder|swpNoActivate)
			}
		}
		procInvalidateRect.Call(uintptr(hwnd), 0, 0)
		return 0
	case wmLatencyRefresh:
		if activeLatencyOverlay != nil {
			activeLatencyOverlay.mu.Lock()
			shouldResize := activeLatencyOverlay.needsResize && !activeLatencyOverlay.inSizeMove && !activeLatencyOverlay.userResized
			activeLatencyOverlay.mu.Unlock()
			if shouldResize {
				activeLatencyOverlay.resizeToContent(hwnd)
			}
		}
		procInvalidateRect.Call(uintptr(hwnd), 0, 0)
		return 0
	case wmClose:
		procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
		return 0
	case wmDestroy:
		if activeLatencyOverlay != nil {
			activeLatencyOverlay.fonts.destroy()
			activeLatencyOverlay.mu.Lock()
			activeLatencyOverlay.hwnd = 0
			activeLatencyOverlay.mu.Unlock()
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func (o *latencyOverlayWindow) gripSize() int32 {
	o.mu.Lock()
	scale := o.effectiveScale
	if scale <= 0 {
		scale = o.scale
	}
	o.mu.Unlock()
	_, _, _, pad := latencyOverlayMetrics(scale)
	size := scaledPx(latencyOverlayResizeGrip, scale, 12) + pad/2
	if size < 16 {
		size = 16
	}
	if size > 42 {
		size = 42
	}
	return int32(size)
}

func (o *latencyOverlayWindow) edgeBorderSize() int32 {
	o.mu.Lock()
	scale := o.effectiveScale
	if scale <= 0 {
		scale = o.scale
	}
	o.mu.Unlock()
	size := scaledPx(latencyOverlayEdgeBorder, scale, 5)
	if size > 12 {
		size = 12
	}
	return int32(size)
}

// reportPlacement 在拖动/缩放结束后把位置写回配置。
func (o *latencyOverlayWindow) reportPlacement() {
	o.mu.Lock()
	hwnd := o.hwnd
	callback := o.onPlacement
	o.mu.Unlock()
	if hwnd == 0 || callback == nil {
		return
	}
	var rc rect
	procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)))
	width, height := int(rc.right-rc.left), int(rc.bottom-rc.top)
	if width <= 0 || height <= 0 {
		return
	}
	o.mu.Lock()
	o.hasPlacement = true
	o.posX, o.posY, o.posW, o.posH = int(rc.left), int(rc.top), width, height
	o.mu.Unlock()
	callback(int(rc.left), int(rc.top), width, height)
}

// ── 颜色 ────────────────────────────────────────────────────────────────────

type latencyRGBA struct {
	r, g, b float64
	a       float64
}

var (
	latencyColBg      = latencyRGBA{16, 24, 36, 1}
	latencyColBorder  = latencyRGBA{103, 232, 249, 0.28}
	latencyColHeader  = latencyRGBA{255, 255, 255, 0.05}
	latencyColZebra   = latencyRGBA{255, 255, 255, 0.035}
	latencyColDivider = latencyRGBA{255, 255, 255, 0.08}
	latencyColTitle   = latencyRGBA{103, 232, 249, 1}
	latencyColText    = latencyRGBA{230, 240, 250, 1}
	latencyColMuted   = latencyRGBA{150, 165, 180, 1}
	latencyColDim     = latencyRGBA{110, 125, 140, 1}
	latencyColGood    = latencyRGBA{126, 231, 135, 1}
	latencyColOK      = latencyRGBA{103, 232, 249, 1}
	latencyColWarn    = latencyRGBA{251, 191, 36, 1}
	latencyColBad     = latencyRGBA{248, 113, 113, 1}
	latencyColSelfTag = latencyRGBA{255, 236, 179, 1}
)

func latencyRTTColor(rtt int) latencyRGBA {
	switch {
	case rtt < 0:
		return latencyColMuted
	case rtt < 60:
		return latencyColGood
	case rtt < 120:
		return latencyColOK
	case rtt < 200:
		return latencyColWarn
	default:
		return latencyColBad
	}
}

func latencyStatusColor(kind int) latencyRGBA {
	switch kind {
	case 0:
		return latencyColGood
	case 1:
		return latencyColWarn
	default:
		return latencyColBad
	}
}

func latencyColorRefRGB(r, g, b float64) uintptr {
	return uintptr(uint8(r)) | uintptr(uint8(g))<<8 | uintptr(uint8(b))<<16
}

// ── 像素合成（预乘 ARGB：0xAARRGGBB，RGB 已乘 alpha） ──────────────────────

func latencyPremul(color latencyRGBA) uint32 {
	a := clamp01(color.a)
	if a <= 0 {
		return 0
	}
	pr := uint32(clamp01(color.r/255)*a*255 + 0.5)
	pg := uint32(clamp01(color.g/255)*a*255 + 0.5)
	pb := uint32(clamp01(color.b/255)*a*255 + 0.5)
	pa := uint32(a*255 + 0.5)
	return pa<<24 | pr<<16 | pg<<8 | pb
}

func clamp01(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

// blendPremul 把 src 合成到 dst 上（都是预乘 ARGB）。
func blendPremul(dst, src uint32) uint32 {
	if src == 0 {
		return dst
	}
	sa := float64((src>>24)&0xFF) / 255
	if sa >= 1 {
		return src
	}
	inv := 1 - sa
	dr := float64((dst>>16)&0xFF) * inv
	dg := float64((dst>>8)&0xFF) * inv
	db := float64(dst&0xFF) * inv
	da := float64((dst>>24)&0xFF) * inv
	r := float64((src>>16)&0xFF) + dr
	g := float64((src>>8)&0xFF) + dg
	b := float64(src&0xFF) + db
	a := float64((src>>24)&0xFF) + da
	if r > 255 {
		r = 255
	}
	if g > 255 {
		g = 255
	}
	if b > 255 {
		b = 255
	}
	if a > 255 {
		a = 255
	}
	return uint32(a)<<24 | uint32(r)<<16 | uint32(g)<<8 | uint32(b)
}

// roundedRectCoverage 返回像素中心在圆角矩形内的覆盖率（0..1，带 1px 抗锯齿）。
func roundedRectCoverage(px, py float64, left, top, right, bottom, radius float64) float64 {
	if px < left-1 || px > right+1 || py < top-1 || py > bottom+1 {
		return 0
	}
	if radius <= 0.5 {
		if px >= left && px <= right && py >= top && py <= bottom {
			return 1
		}
		return 0
	}
	// 严格在圆角内部矩形（非四个圆角区域且远离 1px 抗锯齿边缘）时，覆盖率恒为 1，避免无意义的 Sqrt。
	if (px >= left+radius && px <= right-radius && py >= top+0.5 && py <= bottom-0.5) ||
		(py >= top+radius && py <= bottom-radius && px >= left+0.5 && px <= right-0.5) {
		return 1
	}
	cx := math.Min(math.Max(px, left+radius), right-radius)
	cy := math.Min(math.Max(py, top+radius), bottom-radius)
	dx := px - cx
	dy := py - cy
	dist := math.Sqrt(dx*dx + dy*dy)
	if dist <= radius-0.5 {
		return 1
	}
	if dist >= radius+0.5 {
		return 0
	}
	return radius + 0.5 - dist
}

// latencyCanvas 是一张预乘 ARGB 画布，负责矩形/圆角矩形填充。
type latencyCanvas struct {
	width, height int
	pixels        []uint32
}

func newLatencyCanvas(width, height int) *latencyCanvas {
	return &latencyCanvas{width: width, height: height, pixels: make([]uint32, width*height)}
}

func (c *latencyCanvas) fillRounded(color latencyRGBA, left, top, right, bottom, radius float64, mask *latencyCanvas) {
	src := latencyPremul(color)
	if src == 0 {
		return
	}
	c.fillRoundedCoverage(src, left, top, right, bottom, radius, mask, nil)
}

// fillRoundedRing 只填充圆角矩形的外环（用于 1px 边框，避免内外两次填充叠加导致内部更暗）。
func (c *latencyCanvas) fillRoundedRing(color latencyRGBA, left, top, right, bottom, radius, inset float64) {
	src := latencyPremul(color)
	if src == 0 {
		return
	}
	inL, inT, inR, inB := left+inset, top+inset, right-inset, bottom-inset
	inRad := math.Max(radius-inset, 0)
	// 只扫描边框附近的像素，跳过完全位于内环内部的中心区域（O(周长) 而非 O(面积)）。
	skipStartX := int(math.Ceil(inL + inRad + 1))
	skipEndX := int(math.Floor(inR - inRad - 1))
	skipStartY := int(math.Ceil(inT + inRad + 1))
	skipEndY := int(math.Floor(inB - inRad - 1))

	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	if right > float64(c.width) {
		right = float64(c.width)
	}
	if bottom > float64(c.height) {
		bottom = float64(c.height)
	}
	startX := int(math.Floor(left))
	endX := int(math.Ceil(right))
	startY := int(math.Floor(top))
	endY := int(math.Ceil(bottom))
	for y := startY; y < endY; y++ {
		if y < 0 || y >= c.height {
			continue
		}
		py := float64(y) + 0.5
		inBandY := y >= skipStartY && y < skipEndY
		for x := startX; x < endX; x++ {
			if inBandY && x >= skipStartX && x < skipEndX {
				x = skipEndX - 1
				continue
			}
			if x < 0 || x >= c.width {
				continue
			}
			px := float64(x) + 0.5
			cov := roundedRectCoverage(px, py, left, top, right, bottom, radius) -
				roundedRectCoverage(px, py, inL, inT, inR, inB, inRad)
			if cov <= 0 {
				continue
			}
			if cov > 1 {
				cov = 1
			}
			index := y*c.width + x
			srcScaled := uint32(float64((src>>24)&0xFF)*cov+0.5)<<24 |
				uint32(float64((src>>16)&0xFF)*cov+0.5)<<16 |
				uint32(float64((src>>8)&0xFF)*cov+0.5)<<8 |
				uint32(float64(src&0xFF)*cov+0.5)
			c.pixels[index] = blendPremul(c.pixels[index], srcScaled)
		}
	}
}

func (c *latencyCanvas) fillRoundedCoverage(src uint32, left, top, right, bottom, radius float64, mask *latencyCanvas, subtract func(px, py float64) float64) {
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	if right > float64(c.width) {
		right = float64(c.width)
	}
	if bottom > float64(c.height) {
		bottom = float64(c.height)
	}
	startX := int(math.Floor(left))
	endX := int(math.Ceil(right))
	startY := int(math.Floor(top))
	endY := int(math.Ceil(bottom))
	for y := startY; y < endY; y++ {
		if y < 0 || y >= c.height {
			continue
		}
		for x := startX; x < endX; x++ {
			if x < 0 || x >= c.width {
				continue
			}
			px := float64(x) + 0.5
			py := float64(y) + 0.5
			cov := roundedRectCoverage(px, py, left, top, right, bottom, radius)
			if subtract != nil {
				cov -= subtract(px, py)
			}
			if cov <= 0 {
				continue
			}
			if cov > 1 {
				cov = 1
			}
			index := y*c.width + x
			if mask != nil {
				maskAlpha := float64((mask.pixels[index]>>24)&0xFF) / 255
				cov *= maskAlpha
				if cov <= 0 {
					continue
				}
			}
			srcScaled := uint32(float64((src>>24)&0xFF)*cov+0.5)<<24 |
				uint32(float64((src>>16)&0xFF)*cov+0.5)<<16 |
				uint32(float64((src>>8)&0xFF)*cov+0.5)<<8 |
				uint32(float64(src&0xFF)*cov+0.5)
			c.pixels[index] = blendPremul(c.pixels[index], srcScaled)
		}
	}
}

func (c *latencyCanvas) fillRect(color latencyRGBA, left, top, right, bottom float64, mask *latencyCanvas) {
	c.fillRounded(color, left, top, right, bottom, 0, mask)
}

// ── DIB 与绘制 ──────────────────────────────────────────────────────────────

// createLatencyDIB 建一张 32bpp 顶朝下的 DIB，返回 DC、DIB、原位图句柄与像素指针。
func createLatencyDIB(screenDC uintptr, width, height int) (uintptr, uintptr, uintptr, uintptr) {
	bi := bitmapInfo{
		bmiHeader: bitmapInfoHeader{
			biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			biWidth:       int32(width),
			biHeight:      -int32(height),
			biPlanes:      1,
			biBitCount:    32,
			biCompression: 0,
		},
	}
	var bits uintptr
	dc, _, _ := procCreateCompatDC.Call(screenDC)
	if dc == 0 {
		return 0, 0, 0, 0
	}
	dib, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == 0 {
		procDeleteDC.Call(dc)
		return 0, 0, 0, 0
	}
	oldBmp, _, _ := procSelectObject.Call(dc, dib)
	return dc, dib, oldBmp, bits
}

// buildLatencyTextDraws 生成绘制列表（两种渲染路径共用同一套排版）。
func buildLatencyTextDraws(layout latencyOverlayLayout, title, subtitle, status string, statusKind int, rows []latencyOverlayRow, titleFont, rowFont, smallFont uintptr) []latencyTextDraw {
	draws := make([]latencyTextDraw, 0, len(rows)*4+6)

	draws = append(draws, latencyTextDraw{
		text: title, rc: layout.titleRect, r: latencyColTitle.r, g: latencyColTitle.g, b: latencyColTitle.b,
		alpha: 1, font: titleFont,
	})
	draws = append(draws, latencyTextDraw{
		text: status, rc: layout.pillRect, r: latencyStatusColor(statusKind).r, g: latencyStatusColor(statusKind).g,
		b: latencyStatusColor(statusKind).b, alpha: 1, font: smallFont, align: dtCenter,
	})
	if subtitle != "" {
		draws = append(draws, latencyTextDraw{
			text: subtitle, rc: layout.subRect, r: latencyColMuted.r, g: latencyColMuted.g, b: latencyColMuted.b,
			alpha: 1, font: smallFont,
		})
	}

	headTop := int(layout.headRect.top)
	headBottom := int(layout.headRect.bottom)

	headDraw := func(text string, left, right int, align uint32) {
		draws = append(draws, latencyTextDraw{
			text: text,
			rc:   rect{left: int32(left), top: int32(headTop), right: int32(right), bottom: int32(headBottom)},
			r:    latencyColDim.r, g: latencyColDim.g, b: latencyColDim.b, alpha: 1, font: smallFont, align: align,
		})
	}
	// 表头
	headDraw("槽位", layout.slotX0, layout.slotX1, dtLeft)
	headDraw("玩家", layout.nameX0, layout.nameX1, dtLeft)
	headDraw("延迟", layout.rttX0, layout.rttX1, dtRight)
	headDraw("线路", layout.routeX0, layout.routeX1, dtLeft)

	for index, row := range rows {
		top := layout.rowsTop + index*layout.rowHeight
		bottom := top + layout.rowHeight
		rowRect := func(left, right int) rect {
			return rect{left: int32(left), top: int32(top), right: int32(right), bottom: int32(bottom)}
		}
		slotText := "—"
		if row.Slot >= 0 {
			slotText = strconv.Itoa(row.Slot + 1)
		}
		slotColor := latencyColMuted
		if row.Leader {
			slotColor = latencyColSelfTag
		}
		draws = append(draws, latencyTextDraw{
			text: slotText, rc: rowRect(layout.slotX0, layout.slotX1),
			r: slotColor.r, g: slotColor.g, b: slotColor.b, alpha: 1, font: rowFont,
		})
		nameColor := latencyColText
		if !row.Known {
			nameColor = latencyColMuted
		}
		if row.Local {
			nameColor = latencyColSelfTag
		}
		draws = append(draws, latencyTextDraw{
			text: row.Name, rc: rowRect(layout.nameX0, layout.nameX1),
			r: nameColor.r, g: nameColor.g, b: nameColor.b, alpha: 1, font: rowFont,
		})
		if row.Tag != "" {
			draws = append(draws, latencyTextDraw{
				text: row.Tag, rc: rowRect(layout.tagX0, layout.tagX1),
				r: latencyColSelfTag.r, g: latencyColSelfTag.g, b: latencyColSelfTag.b, alpha: 1, font: smallFont, align: dtRight,
			})
		}
		rttText := "—"
		if row.RTT >= 0 {
			rttText = strconv.Itoa(row.RTT) + "ms"
		}
		rttColor := latencyRTTColor(row.RTT)
		draws = append(draws, latencyTextDraw{
			text: rttText, rc: rowRect(layout.rttX0, layout.rttX1),
			r: rttColor.r, g: rttColor.g, b: rttColor.b, alpha: 1, font: rowFont, align: dtRight,
		})
		routeText := "直连"
		routeColor := latencyColGood
		switch {
		case row.Slot < 0 && !row.Local && !row.Leader:
			routeText = "—"
			routeColor = latencyColMuted
		case row.Local:
			routeText = "本机"
			routeColor = latencyColSelfTag
		case row.State == "connecting" && row.RTT < 0:
			routeText = "连接中"
			routeColor = latencyColWarn
		case row.Relay:
			routeText = "中继"
			routeColor = latencyColWarn
		}
		draws = append(draws, latencyTextDraw{
			text: routeText, rc: rowRect(layout.routeX0, layout.routeX1),
			r: routeColor.r, g: routeColor.g, b: routeColor.b, alpha: 1, font: smallFont,
		})
	}
	return draws
}

// paintLatencyOverlay 逐像素 alpha 渲染；失败则永久退回整窗 alpha 的经典模式。
func paintLatencyOverlay(hwnd syscall.Handle) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}

	var clientRect rect
	procGetClientRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&clientRect)))
	width, height := int(clientRect.right), int(clientRect.bottom)
	if width <= 0 || height <= 0 {
		return
	}

	var rows []latencyOverlayRow
	title := "GBFR 网络监控"
	subtitle := ""
	status := "未连接"
	statusKind := 2
	baseScale := 100
	userResized := false
	bgOpacity := 62
	textOpacity := 100
	classic := false
	if activeLatencyOverlay != nil {
		activeLatencyOverlay.mu.Lock()
		rows = append(rows, activeLatencyOverlay.rows...)
		title = activeLatencyOverlay.title
		subtitle = activeLatencyOverlay.subtitle
		status = activeLatencyOverlay.status
		statusKind = activeLatencyOverlay.statusKind
		baseScale = activeLatencyOverlay.scale
		userResized = activeLatencyOverlay.userResized
		bgOpacity = activeLatencyOverlay.bgOpacity
		textOpacity = activeLatencyOverlay.textOpacity
		classic = activeLatencyOverlay.useClassic
		activeLatencyOverlay.mu.Unlock()
	}

	dpiBaseScale := latencyOverlayDpiAdjustedScale(hwnd, baseScale)
	effectiveScale := computeResponsiveOverlayScale(width, height, len(rows), dpiBaseScale, userResized)
	if activeLatencyOverlay != nil {
		activeLatencyOverlay.mu.Lock()
		activeLatencyOverlay.effectiveScale = effectiveScale
		activeLatencyOverlay.mu.Unlock()
	}

	fontSize, titleSize, _, _ := latencyOverlayMetrics(effectiveScale)
	smallSize := latencyOverlaySmallFontSize(fontSize)

	var titleFont, rowFont, smallFont uintptr
	if activeLatencyOverlay != nil {
		titleFont, rowFont, smallFont = activeLatencyOverlay.fonts.ensure(titleSize, fontSize, smallSize)
	} else {
		titleFont = createLatencyFont(titleSize, fwBold, "Microsoft YaHei UI")
		rowFont = createLatencyFont(fontSize, 400, "Microsoft YaHei UI")
		smallFont = createLatencyFont(smallSize, 400, "Segoe UI")
		if titleFont != 0 {
			defer procDeleteObject.Call(titleFont)
		}
		if rowFont != 0 {
			defer procDeleteObject.Call(rowFont)
		}
		if smallFont != 0 {
			defer procDeleteObject.Call(smallFont)
		}
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC != 0 {
		defer procReleaseDC.Call(0, screenDC)
	}
	measureDC := screenDC
	if measureDC == 0 {
		measureDC = hdc
	}
	metrics := measureLatencyColumnsWithFonts(measureDC, rowFont, smallFont, rows, status, effectiveScale)
	layout := computeLatencyOverlayLayout(width, len(rows), effectiveScale, metrics)

	allDraws := buildLatencyTextDraws(layout, title, subtitle, status, statusKind, rows, titleFont, rowFont, smallFont)
	maxTextBottom := int32(height - layout.pad/2)
	draws := allDraws[:0]
	for _, d := range allDraws {
		if d.rc.right <= d.rc.left || d.rc.bottom <= d.rc.top {
			continue
		}
		if d.rc.top >= maxTextBottom {
			continue
		}
		if d.rc.bottom > maxTextBottom {
			d.rc.bottom = maxTextBottom
		}
		draws = append(draws, d)
	}

	if classic {
		latencyPaintClassic(hdc, clientRect, layout, draws, bgOpacity)
		return
	}

	if screenDC == 0 {
		return
	}

	bgDC, bgDIB, bgOldBmp, bgBits := createLatencyDIB(screenDC, width, height)
	if bgDC == 0 {
		return
	}
	defer func() {
		if bgOldBmp != 0 {
			procSelectObject.Call(bgDC, bgOldBmp)
		}
		procDeleteObject.Call(bgDIB)
		procDeleteDC.Call(bgDC)
	}()

	// 1) 背景卡片（圆角 + 半透明）
	canvas := &latencyCanvas{
		width:  width,
		height: height,
		pixels: unsafe.Slice((*uint32)(unsafe.Pointer(bgBits)), width*height),
	}
	card := latencyRGBA{latencyColBg.r, latencyColBg.g, latencyColBg.b, float64(bgOpacity) / 100}
	canvas.fillRounded(card, 0, 0, float64(width), float64(height), float64(layout.radius), nil)

	// 2) 卡片内衬（用于把 header / 斑马纹裁在圆角内）
	maskCanvas := newLatencyCanvas(width, height)
	inset := 1.0
	maskCanvas.fillRounded(latencyRGBA{255, 255, 255, 1}, inset, inset,
		float64(width)-inset, float64(height)-inset, math.Max(float64(layout.radius)-inset, 0), nil)

	// 3) 边框（只画外环，避免内部二次叠加变暗）
	border := latencyRGBA{latencyColBorder.r, latencyColBorder.g, latencyColBorder.b, latencyColBorder.a * float64(textOpacity) / 100}
	borderInset := math.Max(1.0, 1.25*float64(effectiveScale)/100)
	if borderInset > 2.5 {
		borderInset = 2.5
	}
	canvas.fillRoundedRing(border, 0, 0, float64(width), float64(height), float64(layout.radius), borderInset)

	// 4) 顶部标题栏底色 + 分隔线 + 斑马纹
	headerBottom := float64(layout.subRect.bottom) + float64(layout.pad)/2
	headerTint := latencyRGBA{latencyColHeader.r, latencyColHeader.g, latencyColHeader.b, latencyColHeader.a * float64(textOpacity) / 100}
	canvas.fillRect(headerTint, 0, 0, float64(width), headerBottom, maskCanvas)
	divider := latencyRGBA{latencyColDivider.r, latencyColDivider.g, latencyColDivider.b, latencyColDivider.a * float64(textOpacity) / 100}
	divH := math.Max(1.0, math.Round(float64(effectiveScale)/100))
	canvas.fillRect(divider, inset, headerBottom, float64(width)-inset, headerBottom+divH, maskCanvas)
	canvas.fillRect(divider, inset, float64(layout.headRect.bottom), float64(width)-inset, float64(layout.headRect.bottom)+divH, maskCanvas)
	for index := range rows {
		if index%2 == 0 {
			continue
		}
		top := float64(layout.rowsTop + index*layout.rowHeight)
		if top >= float64(maxTextBottom) {
			break
		}
		bottom := top + float64(layout.rowHeight)
		if bottom > float64(maxTextBottom) {
			bottom = float64(maxTextBottom)
		}
		zebra := latencyRGBA{latencyColZebra.r, latencyColZebra.g, latencyColZebra.b, latencyColZebra.a * float64(textOpacity) / 100}
		canvas.fillRect(zebra, inset, top, float64(width)-inset, bottom, maskCanvas)
	}

	// 5) 状态胶囊
	pillColor := latencyStatusColor(statusKind)
	pill := latencyRGBA{pillColor.r, pillColor.g, pillColor.b, 0.16 * float64(textOpacity) / 100}
	canvas.fillRounded(pill, float64(layout.pillRect.left), float64(layout.pillRect.top),
		float64(layout.pillRect.right), float64(layout.pillRect.bottom),
		float64(layout.pillRect.bottom-layout.pillRect.top)/2, maskCanvas)

	// 6) 右下角缩放提示（随自适应比例缩放）
	gripColor := latencyRGBA{latencyColMuted.r, latencyColMuted.g, latencyColMuted.b, 0.5 * float64(textOpacity) / 100}
	gripStep := float64(4*effectiveScale) / 100
	if gripStep < 2.5 {
		gripStep = 2.5
	}
	gripMargin := math.Max(4.0, float64(layout.pad)*0.5)
	gripThick := math.Max(1.2, 1.5*float64(effectiveScale)/100)
	for line := 0; line < 3; line++ {
		offset := float64(line+1) * gripStep
		right := float64(width) - gripMargin
		bottom := float64(height) - gripMargin
		canvas.fillRect(gripColor, right-offset, bottom-gripThick, right, bottom, maskCanvas)
		canvas.fillRect(gripColor, right-gripThick, bottom-offset, right, bottom, maskCanvas)
	}

	// 7) 文字：白字画在黑底遮罩上，按亮度取覆盖度
	textDC, textDIB, textOldBmp, textBits := createLatencyDIB(screenDC, width, height)
	if textDC != 0 {
		defer func() {
			if textOldBmp != 0 {
				procSelectObject.Call(textDC, textOldBmp)
			}
			procDeleteObject.Call(textDIB)
			procDeleteDC.Call(textDC)
		}()
		procSetBkMode.Call(textDC, transparentBk)
		textPixels := unsafe.Slice((*uint32)(unsafe.Pointer(textBits)), width*height)
		textAlphaRatio := float64(textOpacity) / 100
		var savedFont uintptr
		for _, draw := range draws {
			if draw.rc.right <= draw.rc.left || draw.rc.bottom <= draw.rc.top || draw.font == 0 {
				continue
			}
			clearRectPixels(textPixels, width, height, draw.rc)
			procSetTextColor.Call(textDC, 0x00FFFFFF)
			prev, _, _ := procSelectObject.Call(textDC, draw.font)
			if savedFont == 0 {
				savedFont = prev
			}
			textPtr, _ := syscall.UTF16PtrFromString(draw.text)
			flags := uintptr(dtSingleLine | dtVCenter | dtNoPrefix | dtEndEllipsis | draw.align)
			procDrawTextW.Call(textDC, uintptr(unsafe.Pointer(textPtr)), ^uintptr(0),
				uintptr(unsafe.Pointer(&draw.rc)), flags)
			compositeTextPixels(canvas.pixels, textPixels, width, height, draw, textAlphaRatio)
		}
		if savedFont != 0 {
			procSelectObject.Call(textDC, savedFont)
		}
	}

	var sizeSize sizeT
	sizeSize.cx = int32(width)
	sizeSize.cy = int32(height)
	var srcPoint point
	// SourceConstantAlpha 必须给 255：AC_SRC_ALPHA 模式下它会被再乘一遍，
	// 留 0 会让整张表面全透明 —— 窗口“画成功”却看不见，就是这里。
	blend := blendFunction{blendOp: acSrcOver, sourceConstantAlpha: 255, alphaFormat: acSrcAlpha}
	var dst rect
	procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&dst)))
	ptDst := point{x: dst.left, y: dst.top}
	ulwRet, _, ulwErr := procUpdateLayeredWin.Call(
		uintptr(hwnd),
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sizeSize)),
		bgDC,
		uintptr(unsafe.Pointer(&srcPoint)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ulwAlpha,
	)
	if ulwRet == 0 {
		latencyOverlayLog("UpdateLayeredWindow failed: %v size=%dx%d -> classic fallback", ulwErr, width, height)
		if activeLatencyOverlay != nil {
			activeLatencyOverlay.mu.Lock()
			alreadyClassic := activeLatencyOverlay.useClassic
			activeLatencyOverlay.useClassic = true
			activeLatencyOverlay.mu.Unlock()
			if !alreadyClassic {
				procInvalidateRect.Call(uintptr(hwnd), 0, 1)
			}
		}
		return
	}
	if activeLatencyOverlay != nil {
		activeLatencyOverlay.mu.Lock()
		activeLatencyOverlay.paintCount++
		count := activeLatencyOverlay.paintCount
		activeLatencyOverlay.mu.Unlock()
		if count <= 2 {
			latencyOverlayLog("paint ok #%d size=%dx%d rows=%d bgA=%d textA=%d", count, width, height, len(rows), bgOpacity, textOpacity)
		}
	}
}

// clearRectPixels 把文字遮罩里的一块矩形清零（黑底）。
func clearRectPixels(pixels []uint32, width, height int, rc rect) {
	top := int(rc.top)
	bottom := int(rc.bottom)
	if top < 0 {
		top = 0
	}
	if bottom > height {
		bottom = height
	}
	left := int(rc.left)
	right := int(rc.right)
	if left < 0 {
		left = 0
	}
	if right > width {
		right = width
	}
	for y := top; y < bottom; y++ {
		row := y * width
		for x := left; x < right; x++ {
			pixels[row+x] = 0
		}
	}
}

// compositeTextPixels 用亮度当覆盖度，把文字颜色合成到画布上。
func compositeTextPixels(canvas, text []uint32, width, height int, draw latencyTextDraw, textAlpha float64) {
	top := int(draw.rc.top)
	bottom := int(draw.rc.bottom)
	if top < 0 {
		top = 0
	}
	if bottom > height {
		bottom = height
	}
	left := int(draw.rc.left)
	right := int(draw.rc.right)
	if left < 0 {
		left = 0
	}
	if right > width {
		right = width
	}
	baseAlpha := draw.alpha * textAlpha
	for y := top; y < bottom; y++ {
		row := y * width
		for x := left; x < right; x++ {
			pixel := text[row+x]
			// 白字画在黑底上 → RGB 的亮度就是覆盖度（GDI 不写 alpha）。
			lum := pixel & 0xFF
			if g := (pixel >> 8) & 0xFF; g > lum {
				lum = g
			}
			if r := (pixel >> 16) & 0xFF; r > lum {
				lum = r
			}
			if lum == 0 {
				continue
			}
			cov := float64(lum) / 255 * baseAlpha
			if cov <= 0 {
				continue
			}
			src := uint32(cov*255+0.5)<<24 |
				uint32(draw.r*cov+0.5)<<16 |
				uint32(draw.g*cov+0.5)<<8 |
				uint32(draw.b*cov+0.5)
			index := row + x
			canvas[index] = blendPremul(canvas[index], src)
		}
	}
}

// latencyPaintClassic 经典模式：整窗 alpha + GDI 直绘，保证一定看得见。
func latencyPaintClassic(hdc uintptr, clientRect rect, layout latencyOverlayLayout, draws []latencyTextDraw, bgOpacity int) {
	if activeLatencyOverlay != nil {
		activeLatencyOverlay.mu.Lock()
		hwnd := activeLatencyOverlay.hwnd
		activeLatencyOverlay.mu.Unlock()
		if hwnd != 0 {
			procSetLayeredAttrs.Call(uintptr(hwnd), 0, uintptr(uint32(bgOpacity)*255/100), lwaAlpha)
		}
	}
	bgBrush, _, _ := procCreateSolidBrush.Call(latencyColorRefRGB(latencyColBg.r, latencyColBg.g, latencyColBg.b))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&clientRect)), bgBrush)
	procDeleteObject.Call(bgBrush)

	borderBrush, _, _ := procCreateSolidBrush.Call(latencyColorRefRGB(latencyColBorder.r, latencyColBorder.g, latencyColBorder.b))
	procFrameRect.Call(hdc, uintptr(unsafe.Pointer(&clientRect)), borderBrush)
	procDeleteObject.Call(borderBrush)

	procSetBkMode.Call(hdc, transparentBk)
	var savedFont uintptr
	for _, draw := range draws {
		if draw.font == 0 {
			continue
		}
		procSetTextColor.Call(hdc, latencyColorRefRGB(draw.r, draw.g, draw.b))
		prev, _, _ := procSelectObject.Call(hdc, draw.font)
		if savedFont == 0 {
			savedFont = prev
		}
		textPtr, _ := syscall.UTF16PtrFromString(draw.text)
		flags := uintptr(dtSingleLine | dtVCenter | dtNoPrefix | dtEndEllipsis | draw.align)
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(textPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&draw.rc)), flags)
	}
	if savedFont != 0 {
		procSelectObject.Call(hdc, savedFont)
	}
	latencyOverlayLog("paint classic size=%dx%d draws=%d", int(clientRect.right), int(clientRect.bottom), len(draws))
}
