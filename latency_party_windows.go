//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 内置 PlayFab Party 延迟采集：由 patch_core.dll 在游戏进程内直接查询 PartyWin.dll
// 导出 API（零 hook，不与 xinput9_1_0.dll 冲突），通过 seqlock 共享内存发布快照。
const (
	latencyShmMagic        = uint32(0x54414C47) // "GLAT" LE
	latencyShmVersion      = uint32(1)
	latencyShmSize         = 1200
	latencyShmMaxPeers     = 8
	latencyShmPeersOffset  = 176
	latencyShmPeerSize     = 128
	latencyShmFlagAlive    = uint32(0x01)
	latencyShmStaleMs      = uint64(5000)
	latencyInjectCooldown  = 5 * time.Second
	latencyInjectWaitTotal = 1500 * time.Millisecond

	partyCmdShmMagic        = uint32(0x444D4347) // "GCMD" LE
	partyCmdShmVersion      = uint32(1)
	partyCmdShmSize         = 116
	partyCmdOpKickPeer      = uint32(1)
	partyCmdWaitTimeout     = 3 * time.Second
	partyCmdEventModifyPerm = uint32(0x0002) // EVENT_MODIFY_STATE

	partyCmdResultOk                = int32(0)
	partyCmdResultInvalidRequest    = int32(-1)
	partyCmdResultPartyNotReady     = int32(-2)
	partyCmdResultNotInNetwork      = int32(-3)
	partyCmdResultLocalEpNotFound   = int32(-4)
	partyCmdResultTargetEpNotFound  = int32(-5)
	partyCmdResultSendExportMissing = int32(-6)
	partyCmdResultSendFailed        = int32(-7)
	partyCmdResultException         = int32(-8)
	partyCmdResultUnsupportedOp     = int32(-9)
)

var (
	procOpenFileMappingW = modKernel32.NewProc("OpenFileMappingW")
	procGetTickCount64   = modKernel32.NewProc("GetTickCount64")
	procOpenEventW       = modKernel32.NewProc("OpenEventW")
	procSetEvent         = modKernel32.NewProc("SetEvent")
)

type latencyPartyShmMeta struct {
	Seq            uint32
	UpdatedTickMs  uint64
	PID            uint32
	Flags          uint32
	LastPartyError uint32
	PartyReady     bool
}

func latencyShmNameForPID(pid uint32) string {
	return fmt.Sprintf("Local\\GBFR_PatchCore_Latency_v1_%d", pid)
}

func latencyTickCount64() uint64 {
	ret, _, _ := procGetTickCount64.Call()
	return uint64(ret)
}

func latencyReadCString(buf []byte) string {
	if idx := bytes.IndexByte(buf, 0); idx >= 0 {
		buf = buf[:idx]
	}
	return strings.TrimSpace(string(buf))
}

// parseLatencyPartyShm 解析 patch_core.dll 发布的 1200 字节 LatencyPartyShmV1 快照（纯函数）。
func parseLatencyPartyShm(buf []byte, expectedPID uint32) (latencyBridgeParty, latencyPartyShmMeta, error) {
	if len(buf) < latencyShmSize {
		return latencyBridgeParty{}, latencyPartyShmMeta{}, fmt.Errorf("shared memory too small: %d", len(buf))
	}
	magic := binary.LittleEndian.Uint32(buf[0:4])
	version := binary.LittleEndian.Uint32(buf[4:8])
	seq := binary.LittleEndian.Uint32(buf[8:12])
	structSize := binary.LittleEndian.Uint32(buf[12:16])
	if magic != latencyShmMagic || version != latencyShmVersion || structSize != latencyShmSize {
		return latencyBridgeParty{}, latencyPartyShmMeta{}, fmt.Errorf("invalid shm header magic=0x%X ver=%d size=%d", magic, version, structSize)
	}
	if seq == 0 || (seq&1) != 0 {
		return latencyBridgeParty{}, latencyPartyShmMeta{}, fmt.Errorf("shm writer in progress (seq=%d)", seq)
	}

	meta := latencyPartyShmMeta{
		Seq:            seq,
		UpdatedTickMs:  binary.LittleEndian.Uint64(buf[16:24]),
		PID:            binary.LittleEndian.Uint32(buf[24:28]),
		Flags:          binary.LittleEndian.Uint32(buf[28:32]),
		LastPartyError: binary.LittleEndian.Uint32(buf[32:36]),
		PartyReady:     buf[40] != 0,
	}
	if meta.Flags&latencyShmFlagAlive == 0 {
		return latencyBridgeParty{}, meta, fmt.Errorf("latency collector not alive")
	}
	if expectedPID != 0 && meta.PID != 0 && meta.PID != expectedPID {
		return latencyBridgeParty{}, meta, fmt.Errorf("shm pid mismatch: got %d want %d", meta.PID, expectedPID)
	}

	relayRTT := int(int32(binary.LittleEndian.Uint32(buf[36:40])))
	inNetwork := buf[41] != 0
	peerCount := int(buf[42])
	if peerCount > latencyShmMaxPeers {
		peerCount = latencyShmMaxPeers
	}

	connState := latencyReadCString(buf[48:80])
	if connState == "" {
		if inNetwork {
			connState = "connected"
		} else {
			connState = "not_in_room"
		}
	}
	region := latencyReadCString(buf[80:112])
	localEntityID := latencyReadCString(buf[112:176])

	party := latencyBridgeParty{
		OK:              true,
		PartyHooked:     meta.PartyReady,
		InNetwork:       inNetwork,
		ConnectionState: connState,
		Region:          region,
		RelayRTTMs:      relayRTT,
		LocalEntityID:   localEntityID,
	}

	for i := 0; i < peerCount; i++ {
		base := latencyShmPeersOffset + i*latencyShmPeerSize
		p := buf[base : base+latencyShmPeerSize]
		if p[0] == 0 {
			continue
		}
		isLocal := p[1] != 0
		isRelay := p[2] != 0
		connTypeKnown := p[3] != 0
		uniqueID := binary.LittleEndian.Uint32(p[4:8])
		rttMs := int(int32(binary.LittleEndian.Uint32(p[8:12])))
		peerConnState := latencyReadCString(p[16:40])
		if peerConnState == "" {
			peerConnState = "connected"
		}
		peerConnType := latencyReadCString(p[40:64])
		if peerConnType == "" && connTypeKnown {
			if isRelay {
				peerConnType = "relay"
			} else {
				peerConnType = "direct"
			}
		}
		entityID := latencyReadCString(p[64:128])
		if isLocal && party.LocalEntityID == "" && entityID != "" {
			party.LocalEntityID = entityID
		}
		party.Peers = append(party.Peers, latencyBridgePeer{
			Local:           isLocal,
			EntityID:        entityID,
			UniqueID:        uniqueID,
			RTTMs:           rttMs,
			ConnectionState: peerConnState,
			IsRelay:         isRelay,
			ConnectionType:  peerConnType,
		})
	}
	return party, meta, nil
}

// readLatencyPartyShmView 通过 seqlock 无撕裂地从映射视图读取一份快照。
func readLatencyPartyShmView(view uintptr, expectedPID uint32) (latencyBridgeParty, latencyPartyShmMeta, error) {
	if view == 0 {
		return latencyBridgeParty{}, latencyPartyShmMeta{}, fmt.Errorf("nil shm view")
	}
	seqPtr := (*uint32)(unsafe.Pointer(view + 8))
	src := unsafe.Slice((*byte)(unsafe.Pointer(view)), latencyShmSize)
	var local [latencyShmSize]byte

	for attempt := 0; attempt < 8; attempt++ {
		seq1 := atomic.LoadUint32(seqPtr)
		if seq1 == 0 || (seq1&1) != 0 {
			time.Sleep(time.Millisecond)
			continue
		}
		copy(local[:], src)
		seq2 := atomic.LoadUint32(seqPtr)
		if seq1 != seq2 {
			continue
		}
		return parseLatencyPartyShm(local[:], expectedPID)
	}
	return latencyBridgeParty{}, latencyPartyShmMeta{}, fmt.Errorf("seqlock contention reading latency shm")
}

func openLatencyPartyShm(pid uint32) (windows.Handle, uintptr, error) {
	name, err := windows.UTF16PtrFromString(latencyShmNameForPID(pid))
	if err != nil {
		return 0, 0, err
	}
	r1, _, callErr := procOpenFileMappingW.Call(uintptr(windows.FILE_MAP_READ), 0, uintptr(unsafe.Pointer(name)))
	if r1 == 0 {
		return 0, 0, callErr
	}
	mapping := windows.Handle(r1)
	view, err := windows.MapViewOfFile(mapping, windows.FILE_MAP_READ, 0, 0, latencyShmSize)
	if err != nil {
		_ = windows.CloseHandle(mapping)
		return 0, 0, err
	}
	return mapping, view, nil
}

type latencyPartyClient struct {
	mu            sync.Mutex
	cmdMu         sync.Mutex
	pid           uint32
	mapping       windows.Handle
	view          uintptr
	lastInjectTry time.Time
	lastErr       string
}

var builtinLatencyParty latencyPartyClient

func (c *latencyPartyClient) closeLocked() {
	if c.view != 0 {
		_ = windows.UnmapViewOfFile(c.view)
		c.view = 0
	}
	if c.mapping != 0 {
		_ = windows.CloseHandle(c.mapping)
		c.mapping = 0
	}
}

func (c *latencyPartyClient) tryReadMappedLocked(pid uint32) (latencyBridgeParty, bool) {
	if c.view == 0 {
		m, v, err := openLatencyPartyShm(pid)
		if err != nil {
			return latencyBridgeParty{}, false
		}
		c.mapping = m
		c.view = v
	}
	party, meta, err := readLatencyPartyShmView(c.view, pid)
	if err != nil {
		return latencyBridgeParty{}, false
	}
	nowTick := latencyTickCount64()
	if meta.UpdatedTickMs > 0 && nowTick > meta.UpdatedTickMs && nowTick-meta.UpdatedTickMs > latencyShmStaleMs {
		c.closeLocked()
		return latencyBridgeParty{}, false
	}
	return party, true
}

// fetch 读取内置 patch_core.dll 的 Party 延迟快照；若游戏在运行且尚未注入，自动注入一次（带节流）。
func (c *latencyPartyClient) fetch() (latencyBridgeParty, bool, string) {
	pid, err := findProcessByName(gameExeName)
	if err != nil {
		c.mu.Lock()
		c.closeLocked()
		c.pid = 0
		c.lastInjectTry = time.Time{}
		c.lastErr = ""
		c.mu.Unlock()
		return latencyBridgeParty{}, false, "未检测到游戏进程，请先启动游戏"
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.pid != pid {
		c.closeLocked()
		c.pid = pid
		c.lastInjectTry = time.Time{}
		c.lastErr = ""
	}

	if party, ok := c.tryReadMappedLocked(pid); ok {
		c.lastErr = ""
		return party, true, ""
	}

	// 尚未就绪：按冷却时间尝试注入 patch_core.dll（command="latency_party" 仅启动延迟采集，不动其他 hook）。
	if !c.lastInjectTry.IsZero() && time.Since(c.lastInjectTry) < latencyInjectCooldown {
		if c.lastErr != "" {
			return latencyBridgeParty{}, false, c.lastErr
		}
		return latencyBridgeParty{}, false, "内置延迟采集初始化中…"
	}
	c.lastInjectTry = time.Now()

	if err := injectLatencyPartyDLL(pid); err != nil {
		c.lastErr = err.Error()
		return latencyBridgeParty{}, false, c.lastErr
	}

	deadline := time.Now().Add(latencyInjectWaitTotal)
	for time.Now().Before(deadline) {
		if party, ok := c.tryReadMappedLocked(pid); ok {
			c.lastErr = ""
			return party, true, ""
		}
		time.Sleep(50 * time.Millisecond)
	}
	c.lastErr = "内置延迟采集已注入，正在等待游戏网络模块就绪…"
	return latencyBridgeParty{}, false, c.lastErr
}

func injectLatencyPartyDLL(pid uint32) error {
	patchCoreInjectMu.Lock()
	defer patchCoreInjectMu.Unlock()

	const access = windows.PROCESS_CREATE_THREAD |
		windows.PROCESS_QUERY_INFORMATION |
		windows.PROCESS_VM_OPERATION |
		windows.PROCESS_VM_WRITE |
		windows.PROCESS_VM_READ
	h, err := windows.OpenProcess(access, false, pid)
	if err != nil {
		return fmt.Errorf("无法打开游戏进程进行内置采集（请尝试以管理员身份运行本工具）: %v", err)
	}
	defer windows.CloseHandle(h)

	dllPath, err := extractPatchCoreDLLLocked("latency_party")
	if err != nil {
		return fmt.Errorf("释放内置 patch_core.dll 失败: %v", err)
	}
	if err := injectDLL(h, dllPath); err != nil {
		return fmt.Errorf("注入内置延迟采集模块失败（请尝试以管理员身份运行本工具）: %v", err)
	}
	return nil
}

func partyCmdShmNameForPID(pid uint32) string {
	return fmt.Sprintf("Local\\GBFR_PatchCore_PartyCmd_v1_%d", pid)
}

func partyCmdEventNameForPID(pid uint32) string {
	return fmt.Sprintf("Local\\GBFR_PatchCore_PartyCmdEvt_v1_%d", pid)
}

func validatePartyCmdHeader(buf []byte, expectedPID uint32) error {
	if len(buf) < partyCmdShmSize {
		return fmt.Errorf("kick command shm too small: %d", len(buf))
	}
	magic := binary.LittleEndian.Uint32(buf[0:4])
	version := binary.LittleEndian.Uint32(buf[4:8])
	structSize := binary.LittleEndian.Uint32(buf[8:12])
	pid := binary.LittleEndian.Uint32(buf[12:16])
	ready := binary.LittleEndian.Uint32(buf[16:20])
	if magic != partyCmdShmMagic || version != partyCmdShmVersion || structSize != partyCmdShmSize {
		return fmt.Errorf("invalid kick cmd shm header magic=0x%X ver=%d size=%d", magic, version, structSize)
	}
	if expectedPID != 0 && pid != 0 && pid != expectedPID {
		return fmt.Errorf("kick cmd shm pid mismatch: got %d want %d", pid, expectedPID)
	}
	if ready == 0 {
		return fmt.Errorf("踢出通道尚未就绪，请稍后重试")
	}
	return nil
}

func partyCmdResultError(code int32, partyErr uint32) error {
	switch code {
	case partyCmdResultOk:
		return nil
	case partyCmdResultInvalidRequest:
		return fmt.Errorf("踢出参数无效（缺少目标玩家标识）")
	case partyCmdResultPartyNotReady:
		return fmt.Errorf("游戏联机模块 PartyWin 尚未就绪")
	case partyCmdResultNotInNetwork:
		return fmt.Errorf("当前未处于活跃的联机网络中")
	case partyCmdResultLocalEpNotFound:
		return fmt.Errorf("未找到本机联机端点，请稍后重试")
	case partyCmdResultTargetEpNotFound:
		return fmt.Errorf("未找到目标玩家的联机连接（可能已离房或仍在握手中）")
	case partyCmdResultSendExportMissing:
		return fmt.Errorf("PartyWin.dll 缺少消息发送接口，无法执行踢出")
	case partyCmdResultSendFailed:
		return fmt.Errorf("发送踢出指令失败（PartyError=0x%X）", partyErr)
	case partyCmdResultException:
		return fmt.Errorf("执行踢出指令时发生异常（0x%X）", partyErr)
	case partyCmdResultUnsupportedOp:
		return fmt.Errorf("游戏内已加载旧版模块不支持该踢出指令，请重启游戏后重试")
	default:
		return fmt.Errorf("踢出失败（code=%d, partyErr=0x%X）", code, partyErr)
	}
}

func openPartyCmdShm(pid uint32) (windows.Handle, uintptr, error) {
	name, err := windows.UTF16PtrFromString(partyCmdShmNameForPID(pid))
	if err != nil {
		return 0, 0, err
	}
	const access = windows.FILE_MAP_READ | windows.FILE_MAP_WRITE
	r1, _, callErr := procOpenFileMappingW.Call(uintptr(access), 0, uintptr(unsafe.Pointer(name)))
	if r1 == 0 {
		return 0, 0, callErr
	}
	mapping := windows.Handle(r1)
	view, err := windows.MapViewOfFile(mapping, access, 0, 0, partyCmdShmSize)
	if err != nil {
		_ = windows.CloseHandle(mapping)
		return 0, 0, err
	}
	return mapping, view, nil
}

func signalPartyCmdEvent(pid uint32) {
	name, err := windows.UTF16PtrFromString(partyCmdEventNameForPID(pid))
	if err != nil {
		return
	}
	r1, _, _ := procOpenEventW.Call(uintptr(partyCmdEventModifyPerm), 0, uintptr(unsafe.Pointer(name)))
	if r1 == 0 {
		return
	}
	h := windows.Handle(r1)
	_, _, _ = procSetEvent.Call(uintptr(h))
	_ = windows.CloseHandle(h)
}

// kickPeer 通过 patch_core.dll 的 Party 命令通道向目标端点发送房主踢出包（0x57）。
func (c *latencyPartyClient) kickPeer(entityID string, slot int, uniqueID uint32) error {
	pid, err := findProcessByName(gameExeName)
	if err != nil {
		return fmt.Errorf("未检测到游戏进程，请先启动游戏")
	}

	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()

	mapping, view, err := openPartyCmdShm(pid)
	if err != nil {
		if injErr := injectLatencyPartyDLL(pid); injErr != nil {
			return injErr
		}
		deadline := time.Now().Add(latencyInjectWaitTotal)
		for time.Now().Before(deadline) {
			mapping, view, err = openPartyCmdShm(pid)
			if err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if err != nil {
			return fmt.Errorf("无法打开游戏内踢出通道（如刚更新工具，请尝试重启游戏）: %v", err)
		}
	}
	defer func() {
		_ = windows.UnmapViewOfFile(view)
		_ = windows.CloseHandle(mapping)
	}()

	buf := unsafe.Slice((*byte)(unsafe.Pointer(view)), partyCmdShmSize)
	if err := validatePartyCmdHeader(buf, pid); err != nil {
		return err
	}

	reqSeqPtr := (*uint32)(unsafe.Pointer(view + 20))
	doneSeqPtr := (*uint32)(unsafe.Pointer(view + 24))
	resultPtr := (*int32)(unsafe.Pointer(view + 28))

	curReq := atomic.LoadUint32(reqSeqPtr)
	curDone := atomic.LoadUint32(doneSeqPtr)
	nextSeq := curReq
	if curDone > nextSeq {
		nextSeq = curDone
	}
	nextSeq++
	if nextSeq == 0 {
		nextSeq = 1
	}

	binary.LittleEndian.PutUint32(buf[32:36], 0)
	binary.LittleEndian.PutUint32(buf[36:40], partyCmdOpKickPeer)
	binary.LittleEndian.PutUint32(buf[40:44], uint32(int32(slot)))
	// 对局内槽位压缩后可能与大厅槽位不同；包仅单播发给目标端点，且非匹配槽位会直接忽略，
	// 因此启用 send_all_slots=1 优先发目标槽位并补齐 0..3，确保大厅与对局内均可命中。
	binary.LittleEndian.PutUint32(buf[44:48], 1)
	binary.LittleEndian.PutUint32(buf[48:52], uniqueID)

	for i := 52; i < partyCmdShmSize; i++ {
		buf[i] = 0
	}
	cleanEntity := strings.TrimSpace(entityID)
	if len(cleanEntity) > 63 {
		cleanEntity = cleanEntity[:63]
	}
	copy(buf[52:52+len(cleanEntity)], cleanEntity)

	atomic.StoreUint32(reqSeqPtr, nextSeq)
	signalPartyCmdEvent(pid)

	deadline := time.Now().Add(partyCmdWaitTimeout)
	for time.Now().Before(deadline) {
		if atomic.LoadUint32(doneSeqPtr) == nextSeq {
			resCode := atomic.LoadInt32(resultPtr)
			partyErr := binary.LittleEndian.Uint32(buf[32:36])
			return partyCmdResultError(resCode, partyErr)
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("等待游戏响应踢出指令超时，请稍后重试")
}
