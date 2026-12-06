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
)

var (
	procOpenFileMappingW = modKernel32.NewProc("OpenFileMappingW")
	procGetTickCount64   = modKernel32.NewProc("GetTickCount64")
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
