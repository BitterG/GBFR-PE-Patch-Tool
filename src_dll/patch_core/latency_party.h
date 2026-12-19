#pragma once

#include <cstddef>
#include <cstdint>

// Shared-memory protocol for standalone PlayFab PartyWin.dll latency collection.
// Mapping name: L"Local\\GBFR_PatchCore_Latency_v1_<pid>"
// Ownership mutex: L"Local\\GBFR_PatchCore_LatencyOwner_v1_<pid>"
//
// Reader (Go) seqlock protocol:
//   1. Atomic-load seq (offset 8). If seq == 0 or (seq & 1) != 0, spin/retry.
//   2. Copy sizeof(LatencyPartyShmV1) bytes into a local buffer.
//   3. Atomic-load seq again. If seq1 == seq2, verify magic/version/struct_size.
//      Otherwise retry (up to a few attempts).

static constexpr uint32_t kLatencyShmMagic   = 0x54414C47u; // "GLAT" (LE)
static constexpr uint32_t kLatencyShmVersion = 1u;
static constexpr uint32_t kLatencyMaxPeers   = 8u;

// Bitmask values for LatencyPartyShmV1::flags
static constexpr uint32_t kLatencyFlagCollectorAlive  = 1u << 0; // 0x01
static constexpr uint32_t kLatencyFlagPartyDllLoaded  = 1u << 1; // 0x02
static constexpr uint32_t kLatencyFlagManagerResolved = 1u << 2; // 0x04
static constexpr uint32_t kLatencyFlagInNetwork       = 1u << 3; // 0x08
static constexpr uint32_t kLatencyFlagUsedFallbackExe = 1u << 4; // 0x10

#pragma pack(push, 1)

struct LatencyPeerShmV1
{
    uint8_t  valid;                  // +0   (1)  1 if slot populated, 0 otherwise
    uint8_t  local;                  // +1   (1)  1 if local endpoint
    uint8_t  is_relay;               // +2   (1)  1 if PartyDeviceConnectionType == RelayServer (0)
    uint8_t  connection_type_known;  // +3   (1)  1 if connection type query succeeded
    uint32_t unique_id;              // +4   (4)  uint16_t from PartyEndpointGetUniqueIdentifier zero-extended
    int32_t  rtt_ms;                 // +8   (4)  average device RTT in ms, or -1 if unavailable/local
    uint32_t connection_type_raw;    // +12  (4)  0=RelayServer, 1=DirectPeerConnection, 0xFFFFFFFF=unknown
    char     connection_state[24];   // +16  (24) NUL-terminated ASCII ("connected", etc.)
    char     connection_type[24];    // +40  (24) NUL-terminated ASCII ("direct", "relay", "")
    char     entity_id[64];          // +64  (64) NUL-terminated ASCII PlayFab Entity ID
};

struct LatencyPartyShmV1
{
    uint32_t          magic;                // +0   (4)  0x54414C47 ("GLAT")
    uint32_t          version;              // +4   (4)  1
    volatile uint32_t seq;                  // +8   (4)  seqlock: odd = writing, even = stable
    uint32_t          struct_size;          // +12  (4)  sizeof(LatencyPartyShmV1) = 1200
    uint64_t          updated_tick_ms;      // +16  (8)  GetTickCount64() at publish time
    uint32_t          pid;                  // +24  (4)  GetCurrentProcessId()
    uint32_t          flags;                // +28  (4)  kLatencyFlag* bitmask
    uint32_t          last_party_error;     // +32  (4)  last PartyError (0 = succeeded)
    int32_t           relay_rtt_ms;         // +36  (4)  average relay RTT in ms, or -1
    uint8_t           party_ready;          // +40  (1)  1 if PartyWin.dll & PartyHandle resolved
    uint8_t           in_network;           // +41  (1)  1 if active Party network found
    uint8_t           peer_count;           // +42  (1)  number of valid entries in peers[0..7]
    uint8_t           reserved0;            // +43  (1)  0
    uint32_t          reserved1;            // +44  (4)  0
    char              connection_state[32]; // +48  (32) NUL-terminated ASCII ("connected", "not_in_room", "")
    char              region[32];           // +80  (32) NUL-terminated ASCII (e.g. "JapanEast")
    char              local_entity_id[64];  // +112 (64) NUL-terminated ASCII PlayFab Entity ID
    LatencyPeerShmV1  peers[kLatencyMaxPeers]; // +176 (8 * 128 = 1024)
};

#pragma pack(pop)

static_assert(sizeof(LatencyPeerShmV1) == 128, "LatencyPeerShmV1 must be 128 bytes");
static_assert(offsetof(LatencyPeerShmV1, valid) == 0, "valid offset");
static_assert(offsetof(LatencyPeerShmV1, local) == 1, "local offset");
static_assert(offsetof(LatencyPeerShmV1, is_relay) == 2, "is_relay offset");
static_assert(offsetof(LatencyPeerShmV1, connection_type_known) == 3, "connection_type_known offset");
static_assert(offsetof(LatencyPeerShmV1, unique_id) == 4, "unique_id offset");
static_assert(offsetof(LatencyPeerShmV1, rtt_ms) == 8, "rtt_ms offset");
static_assert(offsetof(LatencyPeerShmV1, connection_type_raw) == 12, "connection_type_raw offset");
static_assert(offsetof(LatencyPeerShmV1, connection_state) == 16, "connection_state offset");
static_assert(offsetof(LatencyPeerShmV1, connection_type) == 40, "connection_type offset");
static_assert(offsetof(LatencyPeerShmV1, entity_id) == 64, "entity_id offset");

static_assert(sizeof(LatencyPartyShmV1) == 1200, "LatencyPartyShmV1 must be 1200 bytes");
static_assert(offsetof(LatencyPartyShmV1, magic) == 0, "magic offset");
static_assert(offsetof(LatencyPartyShmV1, version) == 4, "version offset");
static_assert(offsetof(LatencyPartyShmV1, seq) == 8, "seq offset");
static_assert(offsetof(LatencyPartyShmV1, struct_size) == 12, "struct_size offset");
static_assert(offsetof(LatencyPartyShmV1, updated_tick_ms) == 16, "updated_tick_ms offset");
static_assert(offsetof(LatencyPartyShmV1, pid) == 24, "pid offset");
static_assert(offsetof(LatencyPartyShmV1, flags) == 28, "flags offset");
static_assert(offsetof(LatencyPartyShmV1, last_party_error) == 32, "last_party_error offset");
static_assert(offsetof(LatencyPartyShmV1, relay_rtt_ms) == 36, "relay_rtt_ms offset");
static_assert(offsetof(LatencyPartyShmV1, party_ready) == 40, "party_ready offset");
static_assert(offsetof(LatencyPartyShmV1, in_network) == 41, "in_network offset");
static_assert(offsetof(LatencyPartyShmV1, peer_count) == 42, "peer_count offset");
static_assert(offsetof(LatencyPartyShmV1, reserved0) == 43, "reserved0 offset");
static_assert(offsetof(LatencyPartyShmV1, reserved1) == 44, "reserved1 offset");
static_assert(offsetof(LatencyPartyShmV1, connection_state) == 48, "connection_state offset");
static_assert(offsetof(LatencyPartyShmV1, region) == 80, "region offset");
static_assert(offsetof(LatencyPartyShmV1, local_entity_id) == 112, "local_entity_id offset");
static_assert(offsetof(LatencyPartyShmV1, peers) == 176, "peers offset");

// Starts the singleton PlayFab PartyWin.dll latency collector for this process.
// Safe to call multiple times or across multiple injected copies of patch_core.dll
// in the same game process (guarded by an atomic flag and a per-PID named mutex).
bool StartLatencyPartyCollector();

// Stops the latency collector and releases its thread/mapping/mutex handles.
// Pass processTerminating=true when called from DllMain(DLL_PROCESS_DETACH)
// with lpReserved != nullptr so we never wait on threads under the loader lock.
void StopLatencyPartyCollector(bool processTerminating);

// Shared-memory command channel for Party actions (e.g. in-quest Leader Kick).
// Mapping name: L"Local\\GBFR_PatchCore_PartyCmd_v1_<pid>"
// Event name:   L"Local\\GBFR_PatchCore_PartyCmdEvt_v1_<pid>"
// Owner mutex:  L"Local\\GBFR_PatchCore_PartyCmdOwner_v1_<pid>"
//
// Protocol (Go -> patch_core.dll):
//   1. Verify magic/version/struct_size and ready == 1.
//   2. Populate op, target_slot, send_all_slots, target_unique_id, target_entity_id.
//   3. Atomic-increment request_seq and SetEvent on PartyCmdEvt.
//   4. Poll completed_seq until it equals request_seq, then read result & party_error.

static constexpr uint32_t kPartyCmdShmMagic   = 0x444D4347u; // "GCMD" (LE)
static constexpr uint32_t kPartyCmdShmVersion = 1u;

static constexpr uint32_t kPartyCmdOpKickPeer = 1u;

static constexpr int32_t kPartyCmdResultOk                  = 0;
static constexpr int32_t kPartyCmdResultInvalidRequest      = -1;
static constexpr int32_t kPartyCmdResultPartyNotReady       = -2;
static constexpr int32_t kPartyCmdResultNotInNetwork        = -3;
static constexpr int32_t kPartyCmdResultLocalEpNotFound     = -4;
static constexpr int32_t kPartyCmdResultTargetEpNotFound    = -5;
static constexpr int32_t kPartyCmdResultSendExportMissing   = -6;
static constexpr int32_t kPartyCmdResultSendFailed          = -7;
static constexpr int32_t kPartyCmdResultException           = -8;
static constexpr int32_t kPartyCmdResultUnsupportedOp       = -9;

#pragma pack(push, 1)

struct LatencyPartyCmdShmV1
{
    uint32_t          magic;                // +0   (4)  0x444D4347 ("GCMD")
    uint32_t          version;              // +4   (4)  1
    uint32_t          struct_size;          // +8   (4)  sizeof(LatencyPartyCmdShmV1) = 116
    uint32_t          pid;                  // +12  (4)  GetCurrentProcessId()
    volatile uint32_t ready;                // +16  (4)  1 when handler thread is active
    volatile uint32_t request_seq;          // +20  (4)  incremented by Go after writing request
    volatile uint32_t completed_seq;        // +24  (4)  updated by DLL after finishing request
    volatile int32_t  result;               // +28  (4)  kPartyCmdResult*
    uint32_t          party_error;          // +32  (4)  last PartyError from PartyEndpointSendMessage
    uint32_t          op;                   // +36  (4)  kPartyCmdOp*
    int32_t           target_slot;          // +40  (4)  preferred slot (0..3), or -1 if unknown
    uint32_t          send_all_slots;       // +44  (4)  1 = send slots 0..3 unicast to targetEp
    uint32_t          target_unique_id;     // +48  (4)  optional Party unique_id fallback
    char              target_entity_id[64]; // +52  (64) NUL-terminated ASCII PlayFab Entity ID
};

#pragma pack(pop)

static_assert(sizeof(LatencyPartyCmdShmV1) == 116, "LatencyPartyCmdShmV1 must be 116 bytes");
static_assert(offsetof(LatencyPartyCmdShmV1, magic) == 0, "cmd magic offset");
static_assert(offsetof(LatencyPartyCmdShmV1, version) == 4, "cmd version offset");
static_assert(offsetof(LatencyPartyCmdShmV1, struct_size) == 8, "cmd struct_size offset");
static_assert(offsetof(LatencyPartyCmdShmV1, pid) == 12, "cmd pid offset");
static_assert(offsetof(LatencyPartyCmdShmV1, ready) == 16, "cmd ready offset");
static_assert(offsetof(LatencyPartyCmdShmV1, request_seq) == 20, "cmd request_seq offset");
static_assert(offsetof(LatencyPartyCmdShmV1, completed_seq) == 24, "cmd completed_seq offset");
static_assert(offsetof(LatencyPartyCmdShmV1, result) == 28, "cmd result offset");
static_assert(offsetof(LatencyPartyCmdShmV1, party_error) == 32, "cmd party_error offset");
static_assert(offsetof(LatencyPartyCmdShmV1, op) == 36, "cmd op offset");
static_assert(offsetof(LatencyPartyCmdShmV1, target_slot) == 40, "cmd target_slot offset");
static_assert(offsetof(LatencyPartyCmdShmV1, send_all_slots) == 44, "cmd send_all_slots offset");
static_assert(offsetof(LatencyPartyCmdShmV1, target_unique_id) == 48, "cmd target_unique_id offset");
static_assert(offsetof(LatencyPartyCmdShmV1, target_entity_id) == 52, "cmd target_entity_id offset");
