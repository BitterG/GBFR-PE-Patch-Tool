#include "latency_party.h"

#include <Windows.h>
#include <psapi.h>
#include <cstdio>
#include <cstring>
#include <climits>

namespace
{
// ── PlayFab PartyWin.dll C API declarations (x64, binary-verified) ──────────

using PartyError           = uint32_t;
using PartyBool            = uint8_t;
using PartyString          = const char*;
using PartyHandle          = void*;
using PartyNetworkHandle   = void*;
using PartyLocalUserHandle = void*;
using PartyEndpointHandle  = void*;
using PartyDeviceHandle    = void*;

static constexpr PartyError kPartyErrorSucceeded = 0;

enum PartyNetworkStatistic : uint32_t
{
    kPartyNetStat_AverageRelayServerRoundTripLatencyInMilliseconds = 0,
};

enum PartyEndpointStatistic : uint32_t
{
    // Remote endpoints only; fails on local endpoint.
    kPartyEpStat_AverageDeviceRoundTripLatencyInMilliseconds = 8,
};

enum PartyDeviceConnectionType : uint32_t
{
    kPartyDeviceConn_RelayServer          = 0,
    kPartyDeviceConn_DirectPeerConnection = 1,
};

#pragma pack(push, 1)
struct PartyNetworkDescriptor
{
    char    networkIdentifier[37];            // +0x00 (36-char GUID + NUL)
    char    regionName[20];                   // +0x25 (max 19 chars + NUL)
    uint8_t opaqueConnectionInformation[300]; // +0x39
};
#pragma pack(pop)
static_assert(sizeof(PartyNetworkDescriptor) == 357, "PartyNetworkDescriptor must be 357 bytes");

using FnPartyGetNetworks = PartyError(*)(PartyHandle, uint32_t* networkCount, const PartyNetworkHandle** networks);
using FnPartyGetLocalUsers = PartyError(*)(PartyHandle, uint32_t* userCount, const PartyLocalUserHandle** localUsers);
using FnPartyLocalUserGetEntityId = PartyError(*)(PartyLocalUserHandle, PartyString* entityId);
using FnPartyNetworkGetNetworkDescriptor = PartyError(*)(PartyNetworkHandle, PartyNetworkDescriptor* descriptor);
using FnPartyNetworkGetNetworkStatistics = PartyError(*)(PartyNetworkHandle, uint32_t statCount, const PartyNetworkStatistic* statTypes, uint64_t* statValues);
using FnPartyNetworkGetEndpoints = PartyError(*)(PartyNetworkHandle, uint32_t* endpointCount, const PartyEndpointHandle** endpoints);
using FnPartyNetworkGetDeviceConnectionType = PartyError(*)(PartyNetworkHandle, PartyDeviceHandle, PartyDeviceConnectionType* connType);
using FnPartyEndpointGetEntityId = PartyError(*)(PartyEndpointHandle, PartyString* entityId);
using FnPartyEndpointGetUniqueIdentifier = PartyError(*)(PartyEndpointHandle, uint16_t* uniqueId);
using FnPartyEndpointIsLocal = PartyError(*)(PartyEndpointHandle, PartyBool* isLocal);
using FnPartyEndpointGetDevice = PartyError(*)(PartyEndpointHandle, PartyDeviceHandle* device);
using FnPartyEndpointGetEndpointStatistics = PartyError(*)(
    PartyEndpointHandle endpoint,
    uint32_t targetEndpointCount,
    const PartyEndpointHandle* targetEndpoints,
    uint32_t statisticCount,
    const PartyEndpointStatistic* statisticTypes,
    uint64_t* statisticValues);

// Binary-verified against granblue_fantasy_relink.exe 0x142561980 (GameNetworkPlayFab::SendRawMessage)
// and PartyWin.dll PartyEndpointSendMessage (RVA 0x18BC0).
struct PartyDataBuffer
{
    const void* buffer;          // +0x00 (8)
    uint32_t    bufferByteCount; // +0x08 (4)
    uint32_t    padding;         // +0x0C (4)
};
static_assert(sizeof(PartyDataBuffer) == 16, "PartyDataBuffer must be 16 bytes");

static constexpr uint32_t kPartySendOpt_GuaranteedAndSequential = 3u; // GuaranteedDelivery(1) | SequentialOrdering(2); copies buffer synchronously

using FnPartyEndpointSendMessage = PartyError(*)(
    PartyEndpointHandle endpoint,
    uint32_t targetEndpointCount,
    const PartyEndpointHandle* targetEndpoints,
    uint32_t options,
    const void* queuingConfiguration,
    uint32_t dataBufferCount,
    const PartyDataBuffer* dataBuffers,
    void* messageIdentifier);

// Exact 28-byte wire format built by KickVoteManager::RequestKick (0x140C49802)
// and handled by Packet 0x57 receiver (0x140BC3D40 -> 0x1403A6FA0(1) -> 0x1429552D0).
#pragma pack(push, 1)
struct GbfrLeaderKickPacket
{
    uint32_t header_type;      // +0x00 = 2
    uint32_t packet_id;        // +0x04 = 0x57 (Leader Kick)
    uint32_t total_size;       // +0x08 = 0x1C (28 bytes)
    uint8_t  reliable_flag;    // +0x0C = 1
    uint8_t  pad[3];           // +0x0D..0x0F = 0
    uint32_t target_slot_id;   // +0x10 = target slot (0..3)
    uint32_t reserved0;        // +0x14 = 0
    uint32_t reserved1;        // +0x18 = 0
};
#pragma pack(pop)
static_assert(sizeof(GbfrLeaderKickPacket) == 0x1C, "GbfrLeaderKickPacket must be 28 bytes");

struct PartyApi
{
    HMODULE                               module = nullptr;
    FnPartyGetNetworks                    GetNetworks = nullptr;
    FnPartyGetLocalUsers                  GetLocalUsers = nullptr;
    FnPartyLocalUserGetEntityId           LocalUserGetEntityId = nullptr;
    FnPartyNetworkGetNetworkDescriptor    NetworkGetNetworkDescriptor = nullptr;
    FnPartyNetworkGetNetworkStatistics    NetworkGetNetworkStatistics = nullptr;
    FnPartyNetworkGetEndpoints            NetworkGetEndpoints = nullptr;
    FnPartyNetworkGetDeviceConnectionType NetworkGetDeviceConnectionType = nullptr;
    FnPartyEndpointGetEntityId            EndpointGetEntityId = nullptr;
    FnPartyEndpointGetUniqueIdentifier    EndpointGetUniqueIdentifier = nullptr;
    FnPartyEndpointIsLocal                EndpointIsLocal = nullptr;
    FnPartyEndpointGetDevice              EndpointGetDevice = nullptr;
    FnPartyEndpointGetEndpointStatistics  EndpointGetEndpointStatistics = nullptr;
    FnPartyEndpointSendMessage            EndpointSendMessage = nullptr;
};

// ── Verified AOB signatures ─────────────────────────────────────────────────

// Primary: inside PartyWin.dll (.text, unencrypted, survives GBFR game patches)
// Match +27: disp32 of `lea rax, [rip+disp32]` -> void** g_partyManager
static const char* kPartyWinMgrSlotAob =
    "48 8D 05 ?? ?? ?? ?? 48 89 44 24 38 48 8B C8 FF 15 ?? ?? ?? ?? "
    "90 32 DB 48 8D 05 ?? ?? ?? ??";

// Match +3: uint32_t offset of PartyHandle inside PartyManager (expected 0x600)
static const char* kPartyWinHandleOffAob =
    "48 8B 83 ?? ?? 00 00 40 84 FF 74 2C BA 86 00 00 00";

// Secondary / fallback: inside granblue_fantasy_relink.exe (.text)
// Match +55: disp32 of `mov [rip+disp32], rax` -> static PartyHandle g_partyHandle
static const char* kExePartyHandleInitAob =
    "48 C7 45 F0 00 00 00 00 48 8D 55 F0 48 89 F9 E8 ?? ?? ?? ?? "
    "85 C0 74 18 48 C7 45 F0 00 00 00 00 48 8D 55 F0 89 C1 E8 ?? ?? ?? ?? "
    "E9 ?? ?? ?? ?? 48 8B 45 F0 48 89 05 ?? ?? ?? ??";

// Match +3: disp32 of `mov rcx, [rip+disp32]` -> static PartyHandle g_partyHandle
static const char* kExePartyHandleCleanupAob =
    "48 8B 0D ?? ?? ?? ?? E8 ?? ?? ?? ?? 48 C7 05 ?? ?? ?? ?? 00 00 00 00 "
    "48 C7 45 F0 00 00 00 00 48 8D 55 F0 89 C1 E8 ?? ?? ?? ??";

// ── Collector state ─────────────────────────────────────────────────────────

static constexpr DWORD kPollIntervalMs = 400;
static constexpr size_t kMaxPatternLen = 128;

static volatile LONG         g_started       = 0;
static HANDLE                g_ownerMutex    = nullptr;
static HANDLE                g_shmMapping    = nullptr;
static LatencyPartyShmV1*    g_shmView       = nullptr;
static HANDLE                g_cmdOwnerMutex = nullptr;
static HANDLE                g_cmdMapping    = nullptr;
static LatencyPartyCmdShmV1* g_cmdView       = nullptr;
static HANDLE                g_cmdEvent      = nullptr;
static HANDLE                g_stopEvent     = nullptr;
static HANDLE                g_workerThread  = nullptr;
static uint32_t              g_writeSeq      = 0;
static bool                  g_ownsLatency   = false;
static bool                  g_ownsCmd       = false;

struct CollectorContext
{
    PartyApi  api{};
    uintptr_t partyBase           = 0;
    size_t    partySize           = 0;
    uintptr_t partyMgrSlotAddr    = 0;
    uint32_t  partyHandleOffset   = 0;
    bool      primaryResolved     = false;

    HMODULE   exeModule           = nullptr;
    uintptr_t exeBase             = 0;
    size_t    exeSize             = 0;
    uintptr_t exeHandleSlotAddr   = 0;
    bool      fallbackAttempted   = false;
    uint32_t  primaryNullStreak   = 0;
};

// ── Small pure-C SEH-safe helpers ───────────────────────────────────────────

static bool IsCanonicalUserPtr(const void* ptr)
{
    const uintptr_t addr = reinterpret_cast<uintptr_t>(ptr);
    return addr >= 0x10000u && addr < 0x00007FFFFFFFFFFFu;
}

// PartyHandle is an opaque 64-bit tagged handle (PartyWin.dll sets bit 60 +
// type tag: 0x1000000000000002 | ...), NOT a user-mode virtual address.
// Never pass it to IsCanonicalUserPtr(); only verify non-null and bit 0 == 0.
static bool IsValidOpaquePartyHandle(const void* handle)
{
    const uintptr_t raw = reinterpret_cast<uintptr_t>(handle);
    return raw != 0u && (raw & 1u) == 0u;
}

static void CopyAsciiBounded(char* dst, size_t dstCap, const char* src, size_t maxSrcBytes)
{
    if (!dst || dstCap == 0) return;
    dst[0] = '\0';
    if (!src || !IsCanonicalUserPtr(src)) return;

    const size_t limit = (dstCap - 1) < maxSrcBytes ? (dstCap - 1) : maxSrcBytes;
    size_t i = 0;
    __try
    {
        for (; i < limit; ++i)
        {
            const char c = src[i];
            if (c == '\0') break;
            dst[i] = c;
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        i = 0;
    }
    dst[i] = '\0';
}

static void CopyAsciiLiteral(char* dst, size_t dstCap, const char* lit)
{
    if (!dst || dstCap == 0) return;
    if (!lit)
    {
        dst[0] = '\0';
        return;
    }
    size_t i = 0;
    for (; i + 1 < dstCap && lit[i] != '\0'; ++i)
    {
        dst[i] = lit[i];
    }
    dst[i] = '\0';
}

static bool ReadUInt32Safe(uintptr_t addr, uint32_t* out)
{
    if (!out || addr < 0x10000u) return false;
    __try
    {
        *out = *reinterpret_cast<const uint32_t*>(addr);
        return true;
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        return false;
    }
}

static bool ReadInt32Safe(uintptr_t addr, int32_t* out)
{
    if (!out || addr < 0x10000u) return false;
    __try
    {
        *out = *reinterpret_cast<const int32_t*>(addr);
        return true;
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        return false;
    }
}

static bool ReadPtrSafe(uintptr_t addr, void** out)
{
    if (!out || addr < 0x10000u) return false;
    __try
    {
        *out = *reinterpret_cast<void* const volatile*>(addr);
        return true;
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        *out = nullptr;
        return false;
    }
}

static int HexDigitValue(char c)
{
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return 10 + (c - 'a');
    if (c >= 'A' && c <= 'F') return 10 + (c - 'A');
    return -1;
}

static size_t ParsePattern(const char* pattern, uint8_t* bytes, uint8_t* mask, size_t maxLen)
{
    if (!pattern) return 0;
    size_t count = 0;
    const char* p = pattern;
    while (*p != '\0' && count < maxLen)
    {
        while (*p == ' ' || *p == '\t') ++p;
        if (*p == '\0') break;
        if (*p == '?')
        {
            bytes[count] = 0;
            mask[count] = 0;
            ++count;
            ++p;
            if (*p == '?') ++p;
        }
        else
        {
            const int hi = HexDigitValue(p[0]);
            const int lo = p[1] ? HexDigitValue(p[1]) : -1;
            if (hi < 0 || lo < 0) return 0;
            bytes[count] = static_cast<uint8_t>((hi << 4) | lo);
            mask[count] = 1;
            ++count;
            p += 2;
        }
    }
    return count;
}

static uintptr_t ScanRangeSafe(uintptr_t start, size_t size, const uint8_t* bytes, const uint8_t* mask, size_t len)
{
    if (len == 0 || size < len) return 0;
    const uint8_t* base = reinterpret_cast<const uint8_t*>(start);
    const size_t limit = size - len;
    const uint8_t firstByte = bytes[0];
    const uint8_t firstMask = mask[0];

    __try
    {
        for (size_t i = 0; i <= limit; ++i)
        {
            if (firstMask && base[i] != firstByte) continue;
            size_t j = 1;
            for (; j < len; ++j)
            {
                if (mask[j] && base[i + j] != bytes[j]) break;
            }
            if (j == len)
            {
                return start + i;
            }
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        return 0;
    }
    return 0;
}

// Scans readable committed pages inside [rangeStart, rangeStart + rangeSize).
static uintptr_t ScanReadableSpan(uintptr_t rangeStart, size_t rangeSize, const uint8_t* bytes, const uint8_t* mask, size_t len)
{
    if (len == 0 || rangeSize < len) return 0;
    const uintptr_t rangeEnd = rangeStart + rangeSize;
    if (rangeEnd < rangeStart) return 0;

    uintptr_t cursor = rangeStart;
    while (cursor < rangeEnd)
    {
        MEMORY_BASIC_INFORMATION mbi{};
        if (VirtualQuery(reinterpret_cast<LPCVOID>(cursor), &mbi, sizeof(mbi)) == 0) break;

        const uintptr_t regionBase = reinterpret_cast<uintptr_t>(mbi.BaseAddress);
        uintptr_t regionEnd = regionBase + mbi.RegionSize;
        if (regionEnd <= regionBase) break;
        if (regionEnd > rangeEnd) regionEnd = rangeEnd;

        const bool readable =
            mbi.State == MEM_COMMIT &&
            (mbi.Protect & (PAGE_GUARD | PAGE_NOACCESS)) == 0 &&
            (mbi.Protect & (PAGE_READONLY | PAGE_READWRITE | PAGE_WRITECOPY |
                            PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY)) != 0;

        if (readable && regionEnd > cursor)
        {
            const size_t chunk = static_cast<size_t>(regionEnd - cursor);
            if (chunk >= len)
            {
                const uintptr_t match = ScanRangeSafe(cursor, chunk, bytes, mask, len);
                if (match != 0) return match;
            }
        }
        cursor = regionEnd;
    }
    return 0;
}

static uintptr_t ScanModuleCodeAob(uintptr_t moduleBase, size_t moduleSize, const char* pattern)
{
    if (moduleBase == 0 || moduleSize == 0 || !pattern) return 0;

    uint8_t bytes[kMaxPatternLen]{};
    uint8_t mask[kMaxPatternLen]{};
    const size_t len = ParsePattern(pattern, bytes, mask, kMaxPatternLen);
    if (len == 0) return 0;

    // Collect code sections from PE headers inside SEH so we scan only .text.
    struct SectionSpan
    {
        uintptr_t start;
        size_t    size;
    };
    SectionSpan spans[16]{};
    size_t spanCount = 0;

    __try
    {
        const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(moduleBase);
        if (dos->e_magic == IMAGE_DOS_SIGNATURE && dos->e_lfanew > 0 &&
            static_cast<size_t>(dos->e_lfanew) + sizeof(IMAGE_NT_HEADERS) <= moduleSize)
        {
            const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS*>(moduleBase + dos->e_lfanew);
            if (nt->Signature == IMAGE_NT_SIGNATURE)
            {
                const IMAGE_SECTION_HEADER* sec = IMAGE_FIRST_SECTION(nt);
                for (WORD i = 0; i < nt->FileHeader.NumberOfSections && spanCount < _countof(spans); ++i, ++sec)
                {
                    if ((sec->Characteristics & IMAGE_SCN_CNT_CODE) == 0) continue;
                    const size_t rva = sec->VirtualAddress;
                    const size_t secSize = sec->Misc.VirtualSize ? sec->Misc.VirtualSize : sec->SizeOfRawData;
                    if (secSize == 0 || rva >= moduleSize || secSize > moduleSize - rva) continue;
                    spans[spanCount].start = moduleBase + rva;
                    spans[spanCount].size = secSize;
                    ++spanCount;
                }
            }
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        spanCount = 0;
    }

    if (spanCount > 0)
    {
        for (size_t i = 0; i < spanCount; ++i)
        {
            const uintptr_t match = ScanReadableSpan(spans[i].start, spans[i].size, bytes, mask, len);
            if (match != 0) return match;
        }
        return 0;
    }
    return ScanReadableSpan(moduleBase, moduleSize, bytes, mask, len);
}

static uintptr_t ResolveRipRel(uintptr_t dispAddr, uintptr_t nextRip, uintptr_t moduleBase, size_t moduleSize)
{
    int32_t disp = 0;
    if (!ReadInt32Safe(dispAddr, &disp)) return 0;
    const int64_t targetSigned = static_cast<int64_t>(nextRip) + static_cast<int64_t>(disp);
    if (targetSigned <= 0) return 0;
    const uintptr_t target = static_cast<uintptr_t>(targetSigned);
    if (target < moduleBase || target >= moduleBase + moduleSize) return 0;
    return target;
}

// ── PartyWin.dll & PartyHandle resolution ───────────────────────────────────

static void ResetPartyCache(CollectorContext& ctx)
{
    ctx.api = PartyApi{};
    ctx.partyBase = 0;
    ctx.partySize = 0;
    ctx.partyMgrSlotAddr = 0;
    ctx.partyHandleOffset = 0;
    ctx.primaryResolved = false;
    ctx.primaryNullStreak = 0;
}

template <typename Fn>
static bool ResolveExport(HMODULE mod, const char* name, Fn& out)
{
    out = reinterpret_cast<Fn>(GetProcAddress(mod, name));
    return out != nullptr;
}

static bool EnsurePartyApiAndPrimarySlot(CollectorContext& ctx)
{
    HMODULE mod = GetModuleHandleW(L"PartyWin.dll");
    if (!mod)
    {
        if (ctx.api.module != nullptr) ResetPartyCache(ctx);
        return false;
    }

    if (mod == ctx.api.module && ctx.api.GetNetworks != nullptr)
    {
        return true;
    }

    ResetPartyCache(ctx);
    ctx.api.module = mod;

    bool allExports = true;
    allExports &= ResolveExport(mod, "PartyGetNetworks", ctx.api.GetNetworks);
    allExports &= ResolveExport(mod, "PartyGetLocalUsers", ctx.api.GetLocalUsers);
    allExports &= ResolveExport(mod, "PartyLocalUserGetEntityId", ctx.api.LocalUserGetEntityId);
    allExports &= ResolveExport(mod, "PartyNetworkGetNetworkDescriptor", ctx.api.NetworkGetNetworkDescriptor);
    allExports &= ResolveExport(mod, "PartyNetworkGetNetworkStatistics", ctx.api.NetworkGetNetworkStatistics);
    allExports &= ResolveExport(mod, "PartyNetworkGetEndpoints", ctx.api.NetworkGetEndpoints);
    allExports &= ResolveExport(mod, "PartyNetworkGetDeviceConnectionType", ctx.api.NetworkGetDeviceConnectionType);
    allExports &= ResolveExport(mod, "PartyEndpointGetEntityId", ctx.api.EndpointGetEntityId);
    allExports &= ResolveExport(mod, "PartyEndpointGetUniqueIdentifier", ctx.api.EndpointGetUniqueIdentifier);
    allExports &= ResolveExport(mod, "PartyEndpointIsLocal", ctx.api.EndpointIsLocal);
    allExports &= ResolveExport(mod, "PartyEndpointGetDevice", ctx.api.EndpointGetDevice);
    allExports &= ResolveExport(mod, "PartyEndpointGetEndpointStatistics", ctx.api.EndpointGetEndpointStatistics);
    // Optional export used by the in-quest kick command channel; never block latency collection if absent.
    ResolveExport(mod, "PartyEndpointSendMessage", ctx.api.EndpointSendMessage);

    if (!allExports)
    {
        ResetPartyCache(ctx);
        return false;
    }

    ctx.partyBase = reinterpret_cast<uintptr_t>(mod);
    MODULEINFO mi{};
    if (GetModuleInformation(GetCurrentProcess(), mod, &mi, sizeof(mi)))
    {
        ctx.partySize = static_cast<size_t>(mi.SizeOfImage);
    }

    if (ctx.partySize > 0)
    {
        const uintptr_t mgrMatch = ScanModuleCodeAob(ctx.partyBase, ctx.partySize, kPartyWinMgrSlotAob);
        if (mgrMatch != 0)
        {
            ctx.partyMgrSlotAddr = ResolveRipRel(mgrMatch + 27, mgrMatch + 31, ctx.partyBase, ctx.partySize);
        }

        const uintptr_t offMatch = ScanModuleCodeAob(ctx.partyBase, ctx.partySize, kPartyWinHandleOffAob);
        if (offMatch != 0)
        {
            uint32_t offset = 0;
            if (ReadUInt32Safe(offMatch + 3, &offset) && offset > 0 && offset < 0x10000u)
            {
                ctx.partyHandleOffset = offset;
            }
        }

        ctx.primaryResolved = (ctx.partyMgrSlotAddr != 0 && ctx.partyHandleOffset != 0);
    }

    return true;
}

static void EnsureFallbackExeSlot(CollectorContext& ctx)
{
    if (ctx.exeHandleSlotAddr != 0 || ctx.fallbackAttempted) return;
    ctx.fallbackAttempted = true;

    HMODULE exe = GetModuleHandleW(L"granblue_fantasy_relink.exe");
    if (!exe) exe = GetModuleHandleW(nullptr);
    if (!exe) return;

    MODULEINFO mi{};
    if (!GetModuleInformation(GetCurrentProcess(), exe, &mi, sizeof(mi)) || mi.SizeOfImage == 0) return;

    ctx.exeModule = exe;
    ctx.exeBase = reinterpret_cast<uintptr_t>(exe);
    ctx.exeSize = static_cast<size_t>(mi.SizeOfImage);

    uintptr_t match = ScanModuleCodeAob(ctx.exeBase, ctx.exeSize, kExePartyHandleInitAob);
    if (match != 0)
    {
        ctx.exeHandleSlotAddr = ResolveRipRel(match + 55, match + 59, ctx.exeBase, ctx.exeSize);
    }
    if (ctx.exeHandleSlotAddr == 0)
    {
        match = ScanModuleCodeAob(ctx.exeBase, ctx.exeSize, kExePartyHandleCleanupAob);
        if (match != 0)
        {
            ctx.exeHandleSlotAddr = ResolveRipRel(match + 3, match + 7, ctx.exeBase, ctx.exeSize);
        }
    }
}

static PartyHandle ResolvePartyHandle(CollectorContext& ctx, bool* usedFallback)
{
    if (usedFallback) *usedFallback = false;

    if (ctx.primaryResolved)
    {
        void* mgr = nullptr;
        if (ReadPtrSafe(ctx.partyMgrSlotAddr, &mgr) && IsCanonicalUserPtr(mgr))
        {
            void* handle = nullptr;
            const uintptr_t handleAddr = reinterpret_cast<uintptr_t>(mgr) + ctx.partyHandleOffset;
            if (ReadPtrSafe(handleAddr, &handle) && IsValidOpaquePartyHandle(handle))
            {
                ctx.primaryNullStreak = 0;
                return handle;
            }
        }
        ++ctx.primaryNullStreak;
    }

    // Only touch the 136 MB game binary if primary AOB failed or returned null persistently.
    if (!ctx.primaryResolved || ctx.primaryNullStreak >= 6)
    {
        EnsureFallbackExeSlot(ctx);
        if (ctx.exeHandleSlotAddr != 0)
        {
            void* handle = nullptr;
            if (ReadPtrSafe(ctx.exeHandleSlotAddr, &handle) && IsValidOpaquePartyHandle(handle))
            {
                if (usedFallback) *usedFallback = true;
                return handle;
            }
        }
    }

    return nullptr;
}

// ── SEH-wrapped PartyWin.dll polling ────────────────────────────────────────

static void QueryRemotePeerStatsSafe(
    const PartyApi& api,
    PartyNetworkHandle net,
    PartyEndpointHandle localEp,
    PartyEndpointHandle remoteEp,
    LatencyPeerShmV1* peer)
{
    __try
    {
        if (localEp != nullptr)
        {
            const PartyEndpointHandle targetEp = remoteEp;
            const PartyEndpointStatistic epStat = kPartyEpStat_AverageDeviceRoundTripLatencyInMilliseconds;
            uint64_t epRtt = 0;
            if (api.EndpointGetEndpointStatistics(localEp, 1, &targetEp, 1, &epStat, &epRtt) == kPartyErrorSucceeded &&
                epRtt <= static_cast<uint64_t>(INT32_MAX))
            {
                peer->rtt_ms = static_cast<int32_t>(epRtt);
            }
        }

        PartyDeviceHandle dev = nullptr;
        PartyDeviceConnectionType connType = kPartyDeviceConn_RelayServer;
        if (api.EndpointGetDevice(remoteEp, &dev) == kPartyErrorSucceeded && dev != nullptr &&
            api.NetworkGetDeviceConnectionType(net, dev, &connType) == kPartyErrorSucceeded)
        {
            peer->connection_type_known = 1;
            peer->connection_type_raw = static_cast<uint32_t>(connType);
            if (connType == kPartyDeviceConn_RelayServer)
            {
                peer->is_relay = 1;
                CopyAsciiLiteral(peer->connection_type, sizeof(peer->connection_type), "relay");
            }
            else if (connType == kPartyDeviceConn_DirectPeerConnection)
            {
                peer->is_relay = 0;
                CopyAsciiLiteral(peer->connection_type, sizeof(peer->connection_type), "direct");
            }
            else
            {
                peer->is_relay = 0;
                CopyAsciiLiteral(peer->connection_type, sizeof(peer->connection_type), "unknown");
            }
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        // Leave rtt_ms=-1 / connection_type_known=0 without wiping the network snapshot.
    }
}

static void QueryPartyStateSafe(const PartyApi& api, PartyHandle handle, LatencyPartyShmV1* out)
{
    __try
    {
        // 1) Local user entity ID (optional; also filled from local endpoint below).
        uint32_t localUserCount = 0;
        const PartyLocalUserHandle* localUsersPtr = nullptr;
        PartyLocalUserHandle localUsers[4]{};
        uint32_t copiedLocalUsers = 0;
        if (api.GetLocalUsers(handle, &localUserCount, &localUsersPtr) == kPartyErrorSucceeded &&
            localUserCount > 0 && localUsersPtr != nullptr)
        {
            copiedLocalUsers = localUserCount < _countof(localUsers) ? localUserCount : static_cast<uint32_t>(_countof(localUsers));
            for (uint32_t i = 0; i < copiedLocalUsers; ++i)
            {
                localUsers[i] = localUsersPtr[i];
            }
        }
        if (copiedLocalUsers > 0 && localUsers[0] != nullptr)
        {
            PartyString localEntity = nullptr;
            if (api.LocalUserGetEntityId(localUsers[0], &localEntity) == kPartyErrorSucceeded && localEntity != nullptr)
            {
                CopyAsciiBounded(out->local_entity_id, sizeof(out->local_entity_id), localEntity, sizeof(out->local_entity_id) - 1);
            }
        }

        // 2) Active networks (copy handles immediately to stack before further calls).
        uint32_t netCount = 0;
        const PartyNetworkHandle* netsPtr = nullptr;
        PartyNetworkHandle nets[4]{};
        const PartyError netErr = api.GetNetworks(handle, &netCount, &netsPtr);
        out->last_party_error = netErr;
        if (netErr != kPartyErrorSucceeded)
        {
            out->party_ready = 0;
            out->flags &= ~kLatencyFlagManagerResolved;
            out->in_network = 0;
            out->relay_rtt_ms = -1;
            out->peer_count = 0;
            out->connection_state[0] = '\0';
            return;
        }

        if (netCount == 0 || netsPtr == nullptr)
        {
            out->in_network = 0;
            out->relay_rtt_ms = -1;
            out->peer_count = 0;
            CopyAsciiLiteral(out->connection_state, sizeof(out->connection_state), "not_in_room");
            return;
        }

        const uint32_t copiedNets = netCount < _countof(nets) ? netCount : static_cast<uint32_t>(_countof(nets));
        for (uint32_t i = 0; i < copiedNets; ++i)
        {
            nets[i] = netsPtr[i];
        }

        PartyNetworkHandle net = nets[0];
        if (net == nullptr)
        {
            out->in_network = 0;
            out->relay_rtt_ms = -1;
            out->peer_count = 0;
            CopyAsciiLiteral(out->connection_state, sizeof(out->connection_state), "not_in_room");
            return;
        }

        out->in_network = 1;
        out->flags |= kLatencyFlagInNetwork;
        CopyAsciiLiteral(out->connection_state, sizeof(out->connection_state), "connected");

        // 3) Network region from descriptor.
        PartyNetworkDescriptor desc{};
        if (api.NetworkGetNetworkDescriptor(net, &desc) == kPartyErrorSucceeded)
        {
            CopyAsciiBounded(out->region, sizeof(out->region), desc.regionName, sizeof(desc.regionName));
        }

        // 4) Average relay RTT.
        const PartyNetworkStatistic netStat = kPartyNetStat_AverageRelayServerRoundTripLatencyInMilliseconds;
        uint64_t relayRttVal = 0;
        if (api.NetworkGetNetworkStatistics(net, 1, &netStat, &relayRttVal) == kPartyErrorSucceeded &&
            relayRttVal <= static_cast<uint64_t>(INT32_MAX))
        {
            out->relay_rtt_ms = static_cast<int32_t>(relayRttVal);
        }
        else
        {
            out->relay_rtt_ms = -1;
        }

        // 5) Endpoints (copy handles immediately to stack before iterating).
        uint32_t epCount = 0;
        const PartyEndpointHandle* epsPtr = nullptr;
        PartyEndpointHandle eps[16]{};
        uint32_t copiedEps = 0;
        if (api.NetworkGetEndpoints(net, &epCount, &epsPtr) == kPartyErrorSucceeded &&
            epCount > 0 && epsPtr != nullptr)
        {
            copiedEps = epCount < _countof(eps) ? epCount : static_cast<uint32_t>(_countof(eps));
            for (uint32_t i = 0; i < copiedEps; ++i)
            {
                eps[i] = epsPtr[i];
            }
        }

        // Find local endpoint first (PartyEndpointGetEndpointStatistics requires the local endpoint as arg 1).
        PartyEndpointHandle localEp = nullptr;
        PartyBool epIsLocal[16]{};
        bool epValid[16]{};
        for (uint32_t i = 0; i < copiedEps; ++i)
        {
            PartyEndpointHandle ep = eps[i];
            if (ep == nullptr) continue;
            PartyBool isLocal = 0;
            if (api.EndpointIsLocal(ep, &isLocal) != kPartyErrorSucceeded) continue;
            epValid[i] = true;
            epIsLocal[i] = isLocal;
            if (isLocal && localEp == nullptr)
            {
                localEp = ep;
            }
        }

        uint8_t writtenPeers = 0;
        for (uint32_t i = 0; i < copiedEps && writtenPeers < kLatencyMaxPeers; ++i)
        {
            if (!epValid[i]) continue;
            PartyEndpointHandle ep = eps[i];
            const PartyBool isLocal = epIsLocal[i];

            LatencyPeerShmV1& peer = out->peers[writtenPeers];
            peer.valid = 1;
            peer.local = isLocal ? 1 : 0;
            peer.is_relay = 0;
            peer.connection_type_known = 0;
            peer.unique_id = 0;
            peer.rtt_ms = -1;
            peer.connection_type_raw = 0xFFFFFFFFu;
            CopyAsciiLiteral(peer.connection_state, sizeof(peer.connection_state), "connected");

            PartyString entityId = nullptr;
            if (api.EndpointGetEntityId(ep, &entityId) == kPartyErrorSucceeded && entityId != nullptr)
            {
                CopyAsciiBounded(peer.entity_id, sizeof(peer.entity_id), entityId, sizeof(peer.entity_id) - 1);
                if (isLocal && out->local_entity_id[0] == '\0')
                {
                    CopyAsciiBounded(out->local_entity_id, sizeof(out->local_entity_id), entityId, sizeof(out->local_entity_id) - 1);
                }
            }

            uint16_t uniqueId16 = 0;
            if (api.EndpointGetUniqueIdentifier(ep, &uniqueId16) == kPartyErrorSucceeded)
            {
                peer.unique_id = static_cast<uint32_t>(uniqueId16);
            }

            if (!isLocal)
            {
                QueryRemotePeerStatsSafe(api, net, localEp, ep, &peer);
            }

            ++writtenPeers;
        }

        out->peer_count = writtenPeers;
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        out->last_party_error = 0xE0000001u; // SEH caught during PartyWin poll
        out->in_network = 0;
        out->flags &= ~kLatencyFlagInNetwork;
        out->relay_rtt_ms = -1;
        out->peer_count = 0;
        out->connection_state[0] = '\0';
    }
}

static void PollOnce(CollectorContext& ctx, LatencyPartyShmV1& out)
{
    memset(&out, 0, sizeof(out));
    out.magic = kLatencyShmMagic;
    out.version = kLatencyShmVersion;
    out.struct_size = static_cast<uint32_t>(sizeof(LatencyPartyShmV1));
    out.updated_tick_ms = GetTickCount64();
    out.pid = GetCurrentProcessId();
    out.flags = kLatencyFlagCollectorAlive;
    out.relay_rtt_ms = -1;

    if (!EnsurePartyApiAndPrimarySlot(ctx))
    {
        return;
    }
    out.flags |= kLatencyFlagPartyDllLoaded;

    bool usedFallback = false;
    PartyHandle handle = ResolvePartyHandle(ctx, &usedFallback);
    if (handle == nullptr)
    {
        return;
    }

    out.flags |= kLatencyFlagManagerResolved;
    if (usedFallback)
    {
        out.flags |= kLatencyFlagUsedFallbackExe;
    }
    out.party_ready = 1;

    QueryPartyStateSafe(ctx.api, handle, &out);
}

static void PublishSnapshot(const LatencyPartyShmV1& snap)
{
    if (!g_shmView) return;

    uint32_t oddSeq = g_writeSeq + 1u;
    uint32_t evenSeq = g_writeSeq + 2u;
    if (evenSeq == 0u)
    {
        // Avoid ever publishing stable seq == 0 on wraparound.
        oddSeq = 1u;
        evenSeq = 2u;
    }

    // Ensure static header fields are initialized, then open seqlock window (odd).
    g_shmView->magic = kLatencyShmMagic;
    g_shmView->version = kLatencyShmVersion;
    InterlockedExchange(reinterpret_cast<volatile LONG*>(&g_shmView->seq), static_cast<LONG>(oddSeq));

    // Copy everything after `seq` (+12 .. sizeof) while seq is odd.
    constexpr size_t kPayloadOffset = offsetof(LatencyPartyShmV1, struct_size);
    memcpy(
        reinterpret_cast<uint8_t*>(g_shmView) + kPayloadOffset,
        reinterpret_cast<const uint8_t*>(&snap) + kPayloadOffset,
        sizeof(LatencyPartyShmV1) - kPayloadOffset);

    MemoryBarrier();
    InterlockedExchange(reinterpret_cast<volatile LONG*>(&g_shmView->seq), static_cast<LONG>(evenSeq));
    g_writeSeq = evenSeq;
}

static const char* NormalizeEntityTail(const char* s)
{
    if (!s) return "";
    const char* lastColon = nullptr;
    for (const char* p = s; *p != '\0'; ++p)
    {
        if (*p == ':') lastColon = p;
    }
    return (lastColon && lastColon[1] != '\0') ? (lastColon + 1) : s;
}

static char ToUpperAscii(char c)
{
    return (c >= 'a' && c <= 'z') ? static_cast<char>(c - ('a' - 'A')) : c;
}

static bool EntityIdMatchesNoCase(const char* a, const char* b)
{
    const char* pa = NormalizeEntityTail(a);
    const char* pb = NormalizeEntityTail(b);
    if (!pa || !pb || pa[0] == '\0' || pb[0] == '\0') return false;
    while (*pa != '\0' && *pb != '\0')
    {
        if (ToUpperAscii(*pa) != ToUpperAscii(*pb)) return false;
        ++pa;
        ++pb;
    }
    return *pa == '\0' && *pb == '\0';
}

static int32_t ExecuteKickPeerSafe(
    const PartyApi& api,
    PartyHandle handle,
    const char* targetEntityId,
    uint32_t targetUniqueId,
    int32_t targetSlot,
    bool sendAllSlots,
    uint32_t* outPartyError)
{
    if (outPartyError) *outPartyError = 0;
    if (!api.EndpointSendMessage)
    {
        return kPartyCmdResultSendExportMissing;
    }
    const bool hasEntityId = (targetEntityId != nullptr && targetEntityId[0] != '\0');
    if (!hasEntityId && targetUniqueId == 0)
    {
        return kPartyCmdResultInvalidRequest;
    }

    __try
    {
        uint32_t netCount = 0;
        const PartyNetworkHandle* netsPtr = nullptr;
        const PartyError netErr = api.GetNetworks(handle, &netCount, &netsPtr);
        if (netErr != kPartyErrorSucceeded)
        {
            if (outPartyError) *outPartyError = netErr;
            return kPartyCmdResultPartyNotReady;
        }
        if (netCount == 0 || netsPtr == nullptr || netsPtr[0] == nullptr)
        {
            return kPartyCmdResultNotInNetwork;
        }
        PartyNetworkHandle net = netsPtr[0];

        uint32_t epCount = 0;
        const PartyEndpointHandle* epsPtr = nullptr;
        PartyEndpointHandle eps[16]{};
        const PartyError epErr = api.NetworkGetEndpoints(net, &epCount, &epsPtr);
        if (epErr != kPartyErrorSucceeded || epCount == 0 || epsPtr == nullptr)
        {
            if (outPartyError) *outPartyError = epErr;
            return kPartyCmdResultNotInNetwork;
        }
        const uint32_t copiedEps = epCount < _countof(eps) ? epCount : static_cast<uint32_t>(_countof(eps));
        for (uint32_t i = 0; i < copiedEps; ++i)
        {
            eps[i] = epsPtr[i];
        }

        PartyEndpointHandle localEp = nullptr;
        PartyEndpointHandle targetEp = nullptr;
        for (uint32_t i = 0; i < copiedEps; ++i)
        {
            PartyEndpointHandle ep = eps[i];
            if (ep == nullptr) continue;
            PartyBool isLocal = 0;
            if (api.EndpointIsLocal(ep, &isLocal) != kPartyErrorSucceeded) continue;
            if (isLocal)
            {
                if (localEp == nullptr) localEp = ep;
                continue;
            }
            if (targetEp != nullptr) continue;

            if (hasEntityId)
            {
                PartyString epEntity = nullptr;
                if (api.EndpointGetEntityId(ep, &epEntity) == kPartyErrorSucceeded && epEntity != nullptr)
                {
                    char entityBuf[64]{};
                    CopyAsciiBounded(entityBuf, sizeof(entityBuf), epEntity, sizeof(entityBuf) - 1);
                    if (EntityIdMatchesNoCase(entityBuf, targetEntityId))
                    {
                        targetEp = ep;
                        continue;
                    }
                }
            }
            if (!hasEntityId && targetUniqueId != 0)
            {
                uint16_t uid = 0;
                if (api.EndpointGetUniqueIdentifier(ep, &uid) == kPartyErrorSucceeded &&
                    static_cast<uint32_t>(uid) == targetUniqueId)
                {
                    targetEp = ep;
                }
            }
        }

        if (localEp == nullptr)
        {
            return kPartyCmdResultLocalEpNotFound;
        }
        if (targetEp == nullptr || targetEp == localEp)
        {
            return kPartyCmdResultTargetEpNotFound;
        }

        // Build the ordered list of target slot IDs to send unicast ONLY to targetEp.
        // Packet 0x57 on the receiving client checks:
        //   if (localSlot != pkt.target_slot_id) return; // immediate no-op
        // Because quest-mode slot compaction can differ from lobby slot, sending the
        // preferred slot first followed by any remaining slots in 0..3 (unicast to
        // targetEp only) guarantees a single exact match without affecting any other peer.
        uint32_t slotOrder[5]{};
        uint32_t slotCount = 0;
        if (targetSlot >= 0 && targetSlot <= 7)
        {
            slotOrder[slotCount++] = static_cast<uint32_t>(targetSlot);
        }
        if (sendAllSlots || slotCount == 0)
        {
            for (uint32_t s = 0; s < 4; ++s)
            {
                bool exists = false;
                for (uint32_t k = 0; k < slotCount; ++k)
                {
                    if (slotOrder[k] == s)
                    {
                        exists = true;
                        break;
                    }
                }
                if (!exists && slotCount < _countof(slotOrder))
                {
                    slotOrder[slotCount++] = s;
                }
            }
        }

        uint32_t sentOk = 0;
        PartyError lastErr = kPartyErrorSucceeded;
        for (uint32_t idx = 0; idx < slotCount; ++idx)
        {
            GbfrLeaderKickPacket pkt{};
            pkt.header_type    = 2u;
            pkt.packet_id      = 0x57u;
            pkt.total_size     = static_cast<uint32_t>(sizeof(GbfrLeaderKickPacket));
            pkt.reliable_flag  = 1u;
            pkt.target_slot_id = slotOrder[idx];

            PartyDataBuffer dataBuf{};
            dataBuf.buffer          = &pkt;
            dataBuf.bufferByteCount = static_cast<uint32_t>(sizeof(pkt));

            const PartyEndpointHandle targetList[1] = { targetEp };
            const PartyError err = api.EndpointSendMessage(
                localEp,
                1u,
                targetList,
                kPartySendOpt_GuaranteedAndSequential,
                nullptr,
                1u,
                &dataBuf,
                nullptr);
            if (err == kPartyErrorSucceeded)
            {
                ++sentOk;
            }
            else
            {
                lastErr = err;
            }
        }

        if (outPartyError) *outPartyError = lastErr;
        return sentOk > 0 ? kPartyCmdResultOk : kPartyCmdResultSendFailed;
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        if (outPartyError) *outPartyError = 0xE0000002u;
        return kPartyCmdResultException;
    }
}

static void ProcessPendingCommand(CollectorContext& ctx)
{
    if (!g_cmdView || !g_ownsCmd) return;

    const uint32_t reqSeq = static_cast<uint32_t>(
        InterlockedCompareExchange(reinterpret_cast<volatile LONG*>(&g_cmdView->request_seq), 0, 0));
    const uint32_t doneSeq = static_cast<uint32_t>(
        InterlockedCompareExchange(reinterpret_cast<volatile LONG*>(&g_cmdView->completed_seq), 0, 0));
    if (reqSeq == 0 || reqSeq == doneSeq) return;

    MemoryBarrier();

    const uint32_t op = g_cmdView->op;
    const int32_t targetSlot = g_cmdView->target_slot;
    const bool sendAllSlots = (g_cmdView->send_all_slots != 0);
    const uint32_t targetUniqueId = g_cmdView->target_unique_id;
    char targetEntityId[64]{};
    CopyAsciiBounded(targetEntityId, sizeof(targetEntityId), g_cmdView->target_entity_id, sizeof(targetEntityId) - 1);

    int32_t result = kPartyCmdResultUnsupportedOp;
    uint32_t partyErr = 0;

    if (op == kPartyCmdOpKickPeer)
    {
        if (!EnsurePartyApiAndPrimarySlot(ctx))
        {
            result = kPartyCmdResultPartyNotReady;
        }
        else
        {
            bool usedFallback = false;
            PartyHandle handle = ResolvePartyHandle(ctx, &usedFallback);
            if (handle == nullptr)
            {
                result = kPartyCmdResultPartyNotReady;
            }
            else
            {
                result = ExecuteKickPeerSafe(
                    ctx.api,
                    handle,
                    targetEntityId,
                    targetUniqueId,
                    targetSlot,
                    sendAllSlots,
                    &partyErr);
            }
        }
    }

    g_cmdView->party_error = partyErr;
    InterlockedExchange(reinterpret_cast<volatile LONG*>(&g_cmdView->result), static_cast<LONG>(result));
    MemoryBarrier();
    InterlockedExchange(reinterpret_cast<volatile LONG*>(&g_cmdView->completed_seq), static_cast<LONG>(reqSeq));
}

static DWORD WINAPI LatencyCollectorThread(LPVOID)
{
    CollectorContext ctx{};
    LatencyPartyShmV1 snap{};

    HANDLE waitHandles[2]{};
    DWORD waitCount = 0;
    waitHandles[waitCount++] = g_stopEvent;
    if (g_cmdEvent)
    {
        waitHandles[waitCount++] = g_cmdEvent;
    }

    ULONGLONG lastPollTick = 0;
    for (;;)
    {
        ProcessPendingCommand(ctx);

        const ULONGLONG now = GetTickCount64();
        if (g_ownsLatency && (lastPollTick == 0 || now - lastPollTick >= kPollIntervalMs))
        {
            PollOnce(ctx, snap);
            PublishSnapshot(snap);
            lastPollTick = now;
        }

        DWORD timeoutMs = kPollIntervalMs;
        if (g_ownsLatency && lastPollTick != 0)
        {
            const ULONGLONG elapsed = GetTickCount64() - lastPollTick;
            timeoutMs = (elapsed >= kPollIntervalMs) ? 10 : static_cast<DWORD>(kPollIntervalMs - elapsed);
        }

        const DWORD waitRes = WaitForMultipleObjects(waitCount, waitHandles, FALSE, timeoutMs);
        if (waitRes == WAIT_OBJECT_0)
        {
            break;
        }
    }
    return 0;
}

static void CleanupResourcesLocked()
{
    if (g_workerThread)
    {
        CloseHandle(g_workerThread);
        g_workerThread = nullptr;
    }
    if (g_stopEvent)
    {
        CloseHandle(g_stopEvent);
        g_stopEvent = nullptr;
    }
    if (g_cmdEvent)
    {
        CloseHandle(g_cmdEvent);
        g_cmdEvent = nullptr;
    }
    if (g_cmdView)
    {
        UnmapViewOfFile(g_cmdView);
        g_cmdView = nullptr;
    }
    if (g_cmdMapping)
    {
        CloseHandle(g_cmdMapping);
        g_cmdMapping = nullptr;
    }
    if (g_cmdOwnerMutex)
    {
        CloseHandle(g_cmdOwnerMutex);
        g_cmdOwnerMutex = nullptr;
    }
    if (g_shmView)
    {
        UnmapViewOfFile(g_shmView);
        g_shmView = nullptr;
    }
    if (g_shmMapping)
    {
        CloseHandle(g_shmMapping);
        g_shmMapping = nullptr;
    }
    if (g_ownerMutex)
    {
        CloseHandle(g_ownerMutex);
        g_ownerMutex = nullptr;
    }
    g_ownsLatency = false;
    g_ownsCmd = false;
}

} // namespace

bool StartLatencyPartyCollector()
{
    if (InterlockedCompareExchange(&g_started, 1, 0) != 0)
    {
        return true;
    }

    const DWORD pid = GetCurrentProcessId();
    g_ownsLatency = false;
    g_ownsCmd = false;

    // 1) Try to claim latency collector ownership for this PID.
    wchar_t mutexName[96]{};
    swprintf_s(mutexName, L"Local\\GBFR_PatchCore_LatencyOwner_v1_%lu", static_cast<unsigned long>(pid));
    HANDLE ownerMutex = CreateMutexW(nullptr, FALSE, mutexName);
    if (ownerMutex)
    {
        if (GetLastError() == ERROR_ALREADY_EXISTS)
        {
            CloseHandle(ownerMutex);
        }
        else
        {
            g_ownerMutex = ownerMutex;
            g_ownsLatency = true;
        }
    }

    // 2) Independently try to claim Party command channel ownership for this PID.
    //    This ensures upgrading patch_core.dll into an already-running game process
    //    still brings up the kick command channel even if an older DLL owns latency shm.
    wchar_t cmdMutexName[96]{};
    swprintf_s(cmdMutexName, L"Local\\GBFR_PatchCore_PartyCmdOwner_v1_%lu", static_cast<unsigned long>(pid));
    HANDLE cmdOwnerMutex = CreateMutexW(nullptr, FALSE, cmdMutexName);
    if (cmdOwnerMutex)
    {
        if (GetLastError() == ERROR_ALREADY_EXISTS)
        {
            CloseHandle(cmdOwnerMutex);
        }
        else
        {
            g_cmdOwnerMutex = cmdOwnerMutex;
            g_ownsCmd = true;
        }
    }

    if (!g_ownsLatency && !g_ownsCmd)
    {
        // Another up-to-date patch_core.dll instance in this process already owns both channels.
        return true;
    }

    if (g_ownsLatency)
    {
        wchar_t mappingName[96]{};
        swprintf_s(mappingName, L"Local\\GBFR_PatchCore_Latency_v1_%lu", static_cast<unsigned long>(pid));
        g_shmMapping = CreateFileMappingW(
            INVALID_HANDLE_VALUE,
            nullptr,
            PAGE_READWRITE,
            0,
            static_cast<DWORD>(sizeof(LatencyPartyShmV1)),
            mappingName);
        if (!g_shmMapping)
        {
            CleanupResourcesLocked();
            InterlockedExchange(&g_started, 0);
            return false;
        }

        g_shmView = reinterpret_cast<LatencyPartyShmV1*>(
            MapViewOfFile(g_shmMapping, FILE_MAP_ALL_ACCESS, 0, 0, sizeof(LatencyPartyShmV1)));
        if (!g_shmView)
        {
            CleanupResourcesLocked();
            InterlockedExchange(&g_started, 0);
            return false;
        }

        // Preserve monotonicity if the mapping persisted across an earlier collector instance.
        const uint32_t existingSeq = g_shmView->seq;
        g_writeSeq = (existingSeq & 1u) ? (existingSeq + 1u) : existingSeq;

        // Publish an initial alive header immediately so Go detects readiness without delay.
        LatencyPartyShmV1 initial{};
        initial.magic = kLatencyShmMagic;
        initial.version = kLatencyShmVersion;
        initial.struct_size = static_cast<uint32_t>(sizeof(LatencyPartyShmV1));
        initial.updated_tick_ms = GetTickCount64();
        initial.pid = pid;
        initial.flags = kLatencyFlagCollectorAlive;
        initial.relay_rtt_ms = -1;
        PublishSnapshot(initial);
    }

    if (g_ownsCmd)
    {
        wchar_t cmdMappingName[96]{};
        swprintf_s(cmdMappingName, L"Local\\GBFR_PatchCore_PartyCmd_v1_%lu", static_cast<unsigned long>(pid));
        g_cmdMapping = CreateFileMappingW(
            INVALID_HANDLE_VALUE,
            nullptr,
            PAGE_READWRITE,
            0,
            static_cast<DWORD>(sizeof(LatencyPartyCmdShmV1)),
            cmdMappingName);
        if (g_cmdMapping)
        {
            g_cmdView = reinterpret_cast<LatencyPartyCmdShmV1*>(
                MapViewOfFile(g_cmdMapping, FILE_MAP_ALL_ACCESS, 0, 0, sizeof(LatencyPartyCmdShmV1)));
        }
        if (!g_cmdView)
        {
            if (g_cmdMapping)
            {
                CloseHandle(g_cmdMapping);
                g_cmdMapping = nullptr;
            }
            if (g_cmdOwnerMutex)
            {
                CloseHandle(g_cmdOwnerMutex);
                g_cmdOwnerMutex = nullptr;
            }
            g_ownsCmd = false;
            if (!g_ownsLatency)
            {
                CleanupResourcesLocked();
                InterlockedExchange(&g_started, 0);
                return false;
            }
        }
        else
        {
            memset(g_cmdView, 0, sizeof(LatencyPartyCmdShmV1));
            g_cmdView->magic = kPartyCmdShmMagic;
            g_cmdView->version = kPartyCmdShmVersion;
            g_cmdView->struct_size = static_cast<uint32_t>(sizeof(LatencyPartyCmdShmV1));
            g_cmdView->pid = pid;
            MemoryBarrier();
            InterlockedExchange(reinterpret_cast<volatile LONG*>(&g_cmdView->ready), 1);

            wchar_t cmdEventName[96]{};
            swprintf_s(cmdEventName, L"Local\\GBFR_PatchCore_PartyCmdEvt_v1_%lu", static_cast<unsigned long>(pid));
            g_cmdEvent = CreateEventW(nullptr, FALSE, FALSE, cmdEventName);
        }
    }

    g_stopEvent = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    if (!g_stopEvent)
    {
        CleanupResourcesLocked();
        InterlockedExchange(&g_started, 0);
        return false;
    }

    g_workerThread = CreateThread(nullptr, 0, LatencyCollectorThread, nullptr, 0, nullptr);
    if (!g_workerThread)
    {
        CleanupResourcesLocked();
        InterlockedExchange(&g_started, 0);
        return false;
    }

    return true;
}

void StopLatencyPartyCollector(bool processTerminating)
{
    if (processTerminating)
    {
        // Under DLL_PROCESS_DETACH during process exit, never wait on threads
        // (would deadlock under the OS loader lock). The OS reclaims handles.
        return;
    }

    if (InterlockedCompareExchange(&g_started, 0, 1) == 0)
    {
        return;
    }

    if (g_cmdView && g_ownsCmd)
    {
        InterlockedExchange(reinterpret_cast<volatile LONG*>(&g_cmdView->ready), 0);
    }
    if (g_stopEvent)
    {
        SetEvent(g_stopEvent);
    }
    if (g_workerThread)
    {
        WaitForSingleObject(g_workerThread, 1500);
    }
    if (g_shmView && g_ownsLatency)
    {
        // Mark collector stopped in shared memory before unmapping.
        LatencyPartyShmV1 stopped{};
        stopped.magic = kLatencyShmMagic;
        stopped.version = kLatencyShmVersion;
        stopped.struct_size = static_cast<uint32_t>(sizeof(LatencyPartyShmV1));
        stopped.updated_tick_ms = GetTickCount64();
        stopped.pid = GetCurrentProcessId();
        stopped.flags = 0;
        stopped.relay_rtt_ms = -1;
        PublishSnapshot(stopped);
    }

    CleanupResourcesLocked();
}
