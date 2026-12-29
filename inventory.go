package main

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"gbfrPlayerInfoEdit/internal/backend"
	"golang.org/x/sys/windows"
)

const (
	inventoryStart      = 0x5A0
	inventoryEnd        = 0x4420
	inventoryStride     = 0x20
	inventoryCallerRVA  = 0x4241BC2
	inventoryWriteLimit = 999
)

// The menu loads RCX from the inventory global, then calls the enumerator.
// Resolve both from the same call site and verify the callee before using RCX.
var inventoryCaller = []byte{
	0x48, 0x8B, 0x0D, 0, 0, 0, 0,
	0x44, 0x8B, 0x86, 0xAC, 0x03, 0, 0,
	0x48, 0x8D, 0xBE, 0x40, 0x03, 0, 0,
	0x48, 0x89, 0xFA, 0xE8,
}
var inventoryCallerMask = []bool{
	true, true, true, false, false, false, false,
	true, true, true, true, true, true, true,
	true, true, true, true, true, true, true,
	true, true, true, true,
}

func inventoryTargets(site uintptr, code []byte, base, size uintptr) (uintptr, uintptr, error) {
	n := len(inventoryCaller)
	if len(code) < n+4 || !matchPattern(code, inventoryCaller, inventoryCallerMask) {
		return 0, 0, fmt.Errorf("背包菜单指令不匹配")
	}
	store, err := decodeRIPRelativeMov64Target(site, code[:7])
	if err != nil {
		return 0, 0, err
	}
	disp := int32(binary.LittleEndian.Uint32(code[n:]))
	fn := uintptr(int64(site) + int64(n+4) + int64(disp))
	if size < 0x90 || store < base || store-base > size-8 || fn < base || fn-base > size-0x90 {
		return 0, 0, fmt.Errorf("背包地址超出游戏模块范围")
	}
	return store, fn, nil
}

func matchesInventoryLayout(code []byte) bool {
	// RBX = RCX. RSI walks [RBX+0x5A0, RBX+0x4420), skipping empty IDs.
	return len(code) >= 0x8A &&
		bytes.Equal(code[0x16:0x19], []byte{0x48, 0x89, 0xCB}) &&
		bytes.Equal(code[0x32:0x46], []byte{
			0x48, 0x8D, 0xB3, 0xA0, 0x05, 0, 0, 0x4C, 0x8D, 0xB3, 0x20, 0x44, 0, 0,
			0x41, 0xBF, 0xB0, 0xE0, 0x7A, 0x88,
		}) &&
		bytes.Equal(code[0x70:0x79], []byte{0x48, 0x83, 0xC6, 0x20, 0x4C, 0x39, 0xF6, 0x0F, 0x84}) &&
		bytes.Equal(code[0x7D:0x8A], []byte{
			0x8B, 0x16, 0x4C, 0x39, 0xFA, 0x74, 0xEC, 0x83, 0x7E, 0x04, 0, 0x74, 0xE6,
		})
}

type inventoryTable struct {
	handle windows.Handle
	pid    uint32
	store  uintptr
}

func (a *App) inventoryTableLocked() (inventoryTable, error) {
	if err := a.ensureGameProcessLocked(); err != nil {
		return inventoryTable{}, err
	}
	size, err := getRemoteModuleSize(a.hProcess, a.moduleBase)
	if err != nil {
		return inventoryTable{}, err
	}
	site := a.moduleBase + inventoryCallerRVA
	n := len(inventoryCaller) + 4
	code, err := readMemBytes(a.hProcess, site, n)
	if err != nil || !matchPattern(code, inventoryCaller, inventoryCallerMask) {
		site, err = a.scanPatternUnique(inventoryCaller, inventoryCallerMask, "背包菜单特征")
		if err != nil {
			return inventoryTable{}, err
		}
		code, err = readMemBytes(a.hProcess, site, n)
		if err != nil {
			return inventoryTable{}, err
		}
	}
	store, fn, err := inventoryTargets(site, code, a.moduleBase, size)
	if err != nil {
		return inventoryTable{}, err
	}
	body, err := readMemBytes(a.hProcess, fn, 0x90)
	if err != nil || !matchesInventoryLayout(body) {
		return inventoryTable{}, fmt.Errorf("背包结构不匹配，请关闭其他物品修改器并检查游戏版本")
	}
	return inventoryTable{a.hProcess, a.charaPID, store}, nil
}

type InventoryItem struct {
	Hash     string `json:"hash"`
	NameCN   string `json:"nameCn"`
	NameEN   string `json:"nameEn"`
	Quantity uint32 `json:"quantity"`
	ReadOnly bool   `json:"readOnly"`
	Revision string `json:"revision"`
	root     uintptr
	offset   uintptr
}

func (item *InventoryItem) updateQuantity(pid, quantity uint32) {
	item.Quantity = quantity
	item.Revision = fmt.Sprintf("%d-%x-%x-%s-%d", pid, item.root, item.offset, item.Hash, quantity)
}

func (t inventoryTable) root() (uintptr, error) {
	p, ok := readMemU64(t.handle, t.store)
	if !ok || p < 0x10000 || p > 0x7FFFFFFFFFFF-inventoryEnd || p%8 != 0 {
		return 0, fmt.Errorf("背包尚未就绪，请读档进入城镇后刷新")
	}
	return uintptr(p), nil
}

func (t inventoryTable) read() ([]InventoryItem, error) {
	catalog, err := backend.NewApp().ProgressionGetCatalog()
	if err != nil {
		return nil, err
	}
	root, err := t.root()
	if err != nil {
		return nil, err
	}
	data, err := readMemBytes(t.handle, root+inventoryStart, inventoryEnd-inventoryStart)
	if err != nil {
		return nil, fmt.Errorf("读取背包失败: %w", err)
	}
	byID := make(map[string]uintptr)
	for i := 0; i < len(data); i += inventoryStride {
		id := binary.LittleEndian.Uint32(data[i:])
		if id == 0 || id == EmptyHash {
			continue
		}
		hash := fmt.Sprintf("%08X", id)
		if _, seen := byID[hash]; seen {
			byID[hash] = 0 // Ambiguous slots must never be editable.
			continue
		}
		byID[hash] = inventoryStart + uintptr(i)
	}
	var items []InventoryItem
	for _, def := range catalog.Items {
		offset := byID[def.Hash]
		if offset == 0 || def.Dangerous {
			continue
		}
		q := binary.LittleEndian.Uint32(data[offset-inventoryStart+4:])
		// The game's quantity is signed. Some DLC stacks exceed the editor's
		// write limit and must remain visible without risking a silent reduction.
		if int32(q) < 0 {
			continue
		}
		item := InventoryItem{Hash: def.Hash, NameCN: def.NameCN, NameEN: def.NameEN, root: root, offset: offset}
		item.ReadOnly = q > inventoryWriteLimit
		item.updateQuantity(t.pid, q)
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("未找到可识别的物品，请进入城镇并打开一次持有物菜单后刷新")
	}
	return items, nil
}

func (t inventoryTable) set(hash, revision string, quantity int) (InventoryItem, error) {
	if quantity < 0 || quantity > inventoryWriteLimit {
		return InventoryItem{}, fmt.Errorf("数量必须是 0 到 %d 的整数", inventoryWriteLimit)
	}
	items, err := t.read()
	if err != nil {
		return InventoryItem{}, err
	}
	for _, item := range items {
		if item.Hash != hash || item.Revision != revision || item.ReadOnly {
			continue
		}
		root, err := t.root()
		if err != nil || root != item.root {
			break
		}
		addr := root + item.offset
		before, ok := readMemU64(t.handle, addr)
		id, err := backend.ParseHashHex(hash)
		if err != nil || !ok || uint32(before) != id || uint32(before>>32) != item.Quantity {
			break
		}
		if err := writeUint32Remote(t.handle, addr+4, uint32(quantity)); err != nil {
			return InventoryItem{}, fmt.Errorf("写入物品数量失败: %w", err)
		}
		after, ok := readMemU64(t.handle, addr)
		current, err := t.root()
		if err != nil || current != root || !ok || uint32(after) != id || uint32(after>>32) != uint32(quantity) {
			return InventoryItem{}, fmt.Errorf("已尝试写入，读回校验失败，请刷新确认")
		}
		item.updateQuantity(t.pid, uint32(quantity))
		return item, nil
	}
	return InventoryItem{}, fmt.Errorf("背包已变化或该物品不可编辑，请刷新后重新选择")
}

func (a *App) InventoryList() ([]InventoryItem, error) {
	autoChatLifecycleMu.Lock()
	defer autoChatLifecycleMu.Unlock()
	table, err := a.inventoryTableLocked()
	if err != nil {
		return nil, err
	}
	return table.read()
}

func (a *App) InventorySetOne(hash, revision string, quantity int) (InventoryItem, error) {
	autoChatLifecycleMu.Lock()
	defer autoChatLifecycleMu.Unlock()
	table, err := a.inventoryTableLocked()
	if err != nil {
		return InventoryItem{}, err
	}
	return table.set(hash, revision, quantity)
}
