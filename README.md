<p align="center">
  <img src="build/appicon.png" width="128" alt="GBFR Save Editor icon" />
</p>

# GBFR 存档修改工具

[English README](README_EN.md)

适用于 **Granblue Fantasy: Relink（碧蓝幻想：Relink）** 的 Windows 桌面工具，提供存档编辑、因子、召唤石、祝福、配装编辑、运行时修改、自动聊天与怪物增强等功能。

> 工具默认使用英文。首次启动请在「语言」页选择 **English** 或 **简体中文**；选择会保存在本机，并在下次启动时恢复。

<img src="https://img.shields.io/github/downloads/BitterG/GBFR-PE-Patch-Tool/total" alt="GitHub downloads" />

## 功能概览

顶部导航按使用场景分为折叠分组（**语言**、**角色装备**、**数据**）与常驻页签（**怪物增强**、**自动聊天**、**杂项**）。

### 角色装备（存档 & 运行时内存）

- **因子生成** — 搜索因子，设置因子等级、主/副特性及等级；支持队列批量写入和删除已有因子。
- **因子生成-新** — 纯 AOB 扫描读取游戏当前选中的因子，直接编辑因子、主/副特性与等级；包含 DLC / Endless Ragnarok 数据与合法性规则校验。
- **因子配装复出** — 从导出或分享数据恢复角色配装。
- **完整离线配装** — 在不连接游戏的情况下查看和编辑角色装备、因子、专精与祝福配置（支持从 `villith/relink-logs` 导入玩家配装 JSON）。
- **祝福生成** — 搜索祝福，配置三个特性及等级，使用队列批量生成。
- **祝福生成-新** — 纯 AOB 扫描读取游戏当前选中的武器祝福并编辑其特性与等级。
- **召唤石** — 轻量级进程连接（兼容角色尚不完整的新存档）与 AOB 保存模式；支持编辑召唤石种类（含稀有度 5 新召唤石）、主词条（等级上限 15）及 1～3 阶副词条（3 阶限制索引 `0..2`）。
- **上限突破** — 基于 AOB 扫描实时读取、刷新、编辑并保存角色上限突破四个能力槽。
- **原地修改** — 因子与祝福存档工具支持直接覆盖输入存档；操作前务必先备份。

### 数据

- **角色次数统计** — 连接运行中的游戏，查看并批量修改角色使用次数。
- **背包物品** — 先备份存档，在单机城镇点击「刷新背包」，按中英文名或 ID 选择已有物品，输入 0–999 并点击「只修改这件物品」。当前数量超过 999 的物品只读。重新打开「持有物」查看结果，读档后数量可能还原。[实现与验证](docs/inventory.md)
- **副本次数** — 扫描存档槽位，查看任务/副本通关次数与存档摘要。
- **解锁称号** — 在存档中查看并批量解锁称号。

### 怪物增强（常驻页签）

基于 AOB/RVA 注入内置 `patch_core.dll` 开启增强，关闭时由 Go 侧恢复原始指令字节（需主机或单人模式生效）：

- **怪物多倍血** — 按倍率放大怪物实际生命值，自动覆盖备用/多 Boss 分支。
- **受伤倍率（自己）** — 单人模式下调整自身受到的伤害倍率。
- **怪物多倍昏厥条** — 按倍率放大怪物昏厥积累速度。
- **怪物 Overdrive 状态** — 支持设为 `空条`、`满黄条` 或 `自动OD`（退出 OD 后自动补满黄条）。
- **OD 条变化率** — 按倍率缩放 OD 条积累与消耗速度，兼容多条内联路径（含别西卜、双 Boss 等）。

### 自动聊天（常驻页签）

通过注入游戏内 `sendMessage` / `Present` 链路直接调用游戏聊天函数发送消息（不模拟键盘按键，支持 AOB 定位与备用 RVA）：

- **手动与定时发送** — 支持立即发送与定时循环发送（最小间隔 `3 秒`）。
- **分组热键文字模板** — 自定义模板与全局热键（支持单键或组合键，仅在游戏窗口处于前台时触发），可按分组切换生效范围。
- **发送频率限制** — 手动、定时、热键与 HTTP 接口共用 `1 秒 1 条` 的发送频率保护。
- **外部接入（HTTP 服务）** — 仅监听本机 `127.0.0.1:<port>`（默认端口 `17395`），供脚本、OBS、聊天桥或自动化工具调用：

```powershell
# PowerShell 示例（使用 curl.exe，避免 PowerShell 的 curl 别名）
curl.exe -X POST http://127.0.0.1:17395/api/chat/send -H "Content-Type: application/json" -d "{\"text\":\"hi\"}"
```

### 杂项（常驻页签）

运行时功能需要游戏正在运行；部分功能可能要求以管理员身份启动工具：

- **货币编辑** — 通过多候选 AOB 读取与修改 **金币**、**MSP**、**紫 MSP** 及 **CP（极沌空域）**；支持按项容错读取（CP 尚未进入对应模式未加载时，金币/MSP/紫 MSP 仍可正常编辑，不可用项显示为「暂不可用」），写入后会回读校验并拦截空输入误写成 `0`。
- **升级/强化/练成不材料消耗** — 替代原药水功能，仅阻止材料负数消耗，副本奖励、药水等正常获得不受影响（建议用完即关）。
- **玩家坐标 & 飞行模式** — AOB 定位实时读写 `X/Y/Z` 坐标，支持世界轴方向飞行（游戏前台时响应 `W/A/S/D` 与 `Space/Ctrl`）。
- **团队伤害记录** — 依赖怪物多倍血自动统计队伍真实伤害（剔除溢出伤害，按当前怪物血量倍率折算），支持独立桌面悬浮窗、字号调整与清零。
- **任务结算倒计时 / 零帧开箱** — AOB 定位后动态写入倒计时秒数（设为 `0` 可实现零帧开箱）。
- **可连续挑战（>10 次）** — AOB 定位后 NOP 挑战计数递增，突破十连战限制。
- **小钳蟹相关** — 普通/漆黑小钳蟹背包数量辅助（开启 10 秒后自动恢复正常）与成就辅助。
- **巴武掉落 100%** — AOB 定位移除原型巴哈姆特巴武 lot 的 80% 排除判定，保留角色解锁与未拥有校验。
- **游戏内全称号解锁**、**脸部符文显示（紫色皮肤包）** — 运行时切换显示/解锁状态。
- **检查更新** — 从 GitHub Releases 检查新版本。

### 本地化

- 支持 **English** 与 **简体中文** 界面即时切换。
- 因子、特性、祝福、召唤石及运行时目录名称均随界面语言切换显示，并有回归测试覆盖翻译完整性。

## 使用前须知

1. 写入存档或使用原地修改前，先备份存档。
2. 运行时内存修改与怪物增强在多人联机中可能影响其他玩家；使用前请告知队友。
3. 绝大多数运行时功能已改为 AOB 特征扫描以提升跨版本兼容性，但游戏大版本更新后仍可能部分失效，请以 Release 说明和实测为准。

默认存档路径：

```text
C:\Users\<用户名>\AppData\Local\GBFR\Saved\SaveGames\
```

## 快速使用

### 存档、因子、祝福与召唤石

1. 在「角色装备」或「数据」分组下打开对应标签页（如「因子生成」「祝福生成」「召唤石」「副本次数」等）。
2. 点击「浏览」选择 `.dat` 存档，或直接选用自动扫描出的存档槽位；内存版功能（如「因子生成-新」「祝福生成-新」「召唤石」）需先启动游戏并连接进程。
3. 配置需要修改的内容后，建议先输出到新文件验证，确认无误后再使用「原地修改」。

### 运行时、怪物增强与自动聊天

1. 启动游戏并进入存档。
2. 打开「怪物增强」「自动聊天」「杂项」「上限突破」或「角色次数统计」。
3. 点击连接/刷新进程，按界面提示启用、写入或恢复设置。
4. 重启游戏后，运行时设置需重新连接并按需重新应用。

### 怪物增强补充说明

- 「怪物多倍血」输入 `10` 表示等效 `10 倍生命值`。
- 「受伤倍率（自己）」输入 `10` 表示单人模式下受到的伤害变为 `10 倍`。
- 「OD 条变化率」输入 `10` 表示 OD 条变化速度变为 `10 倍`（本次增长 100 变为 1000），输入 `0.1` 变为 `1/10`（100 变为 10），输入 `1` 不缩放；增长与 OD 中扣减同比例缩放。
- 「怪物 Overdrive 状态」支持 `空条`、`满黄条`（应用一次）和 `自动OD`（检测到退出 OD 后自动补满黄条，红条期间不重复触发）。
- 怪物增强与自动聊天均依赖内置的 `patch_core.dll`（运行时自动释放到临时目录并注入，无需手动复制）。

## 构建

### 环境要求

- Windows amd64
- Go 1.23+
- [Bun](https://bun.sh/)（优先使用）或 Node.js + npm
- [Wails CLI v2](https://wails.io/docs/gettingstarted/installation)
- Microsoft Edge WebView2 Runtime
- Visual Studio / MSBuild（`build-windows.bat` 会自动调用 `build_dll.bat` 编译 `src_dll/patch_core`）

安装 Wails：

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

### Windows 一键构建

根目录的 `build-windows.bat` 会依次完成：**编译 `patch_core.dll` → 生成 Wails 绑定 → 构建前端（优先 `bun`，否则 `npm`）→ 打包桌面端应用**：

```powershell
.\build-windows.bat
```

构建产物：

```text
build\bin\GBFR PE Patch Tool.exe
build\bin\patch_core.dll
```

### 手动 / 分步构建

```powershell
# 仅重新编译注入 DLL（Release x64）
.\build_dll.bat

# 安装前端依赖
cd frontend
bun install   # 或 npm install
cd ..

# 开发模式
wails dev

# 完整构建
wails build

# 跳过前端编译仅构建 Go
wails build -s -skipembedcreate
```

## 数据与项目结构

主要数据位于 `data/`，并嵌入最终二进制：

| 路径 | 说明 |
| --- | --- |
| `data/sigils.json` | 因子定义 |
| `data/traits.json` | 因子特性定义 |
| `data/secondary-trait-rules.json` | 副特性兼容性规则 |
| `data/sigil-legality.json` | 因子合法性校验规则 |
| `data/wrightstones.json` | 祝福定义 |
| `data/wrightstone_traits.json` | 祝福特性定义 |
| `data/summons.json` | 召唤石定义 |
| `data/summon_base_params.json` | 召唤石基础参数 |
| `data/summon_skills.json` | 召唤石主词条技能定义 |
| `data/summon_sub_params.json` | 召唤石 1～3 阶副词条参数 |
| `data/badges.json` | 称号数据 |
| `data/quest_id.csv` / `data/quest_names_i18n.csv` | 任务 ID 与多语言名称映射 |
| `sigil_locale.go` / `wrightstone_locale.go` | 因子、祝福与运行时目录本地化映射 |

关键目录与文件：

```text
.
├── main.go, app.go                 # Wails 入口、运行时内存读写与各补丁控制
├── auto_chat.go, external_api.go   # 自动聊天逻辑、全局热键与本地 HTTP 接口
├── flight.go                       # 玩家飞行模式与世界轴控制
├── damage_overlay_windows.go       # 团队伤害统计桌面悬浮窗
├── sigil_*.go                      # 因子、内存因子与配装相关逻辑
├── wrightstone_*.go                # 祝福与武器祝福相关逻辑
├── save_*.go                       # 存档扫描、解析和写回
├── overlimit.go                    # 上限突破编辑
├── summon_*.go                     # 召唤石编辑
├── badge_store.go                  # 称号数据读取与修改
├── internal/                       # 离线配装、导入导出（JSON / relink-logs）与规则校验
├── frontend/src/components/        # Vue 界面组件
├── src_dll/patch_core/             # 怪物增强与自动聊天注入 DLL 源码
├── data/                           # 嵌入式 JSON/CSV 数据
├── build_dll.bat                   # MSBuild 编译 patch_core.dll 脚本
└── build-windows.bat               # Windows 一键构建脚本
```

## 支持

如果本项目帮你节省了时间或带来更多乐趣，欢迎请我喝杯咖啡。完全自愿，不影响功能优先级或问题处理顺序。

<p align="center">
  <img src="./QRcode.png" width="256" alt="微信支付二维码" />
</p>

## 免责声明与致谢

本工具仅供学习研究使用。使用本工具修改游戏文件、存档或运行时内存所产生的一切后果由使用者自行承担。

- 因子存档解析参考 [GBFR-Sigil-Generator](https://github.com/Xzire91x/GBFR-Sigil-Generator)。
- 祝福添加解析参考 [GBFR-Wrightstone-Generator](https://github.com/Xzire91x/GBFR-Wrightstone-Generator)。
- 存档解析基于 [GBFRDataTools.SaveFile](https://github.com/Nenkai/GBFRDataTools/tree/master/GBFRDataTools.SaveFile)。
- 存档角色配装编辑参考 [Whitelinker574/GBFR-PE-Patch-Tool](https://github.com/Whitelinker574/GBFR-PE-Patch-Tool)。
