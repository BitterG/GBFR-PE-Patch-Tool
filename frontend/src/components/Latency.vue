<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  LatencySnapshot,
  LatencyKickPlayer,
  LatencyOverlaySetEnabled,
  LatencyOverlaySetScale,
  LatencyOverlaySetOpacity,
  LatencyOverlaySetTextOpacity,
  LatencyOverlayResetPosition,
  LatencyMemberDebug,
  LatencyPeerDebugList,
  LatencySlotDebugInfo,
} from '../../wailsjs/go/main/App'
import { translate as t } from '../i18n'

const snapshot = ref({
  ok: false,
  error: '',
  source: '',
  bridgeUrl: '',
  bridgeReady: false,
  inParty: false,
  region: '',
  relayRttMs: -1,
  connectionState: '',
  hostName: '',
  hostPlatform: '',
  localIsHost: false,
  playerCount: 0,
  slotCount: 0,
  players: [],
  members: [],
  updatedAt: '',
})
const loading = ref(false)
const autoRefresh = ref(true)
const overlayEnabled = ref(false)
const overlayBusy = ref(false)
const scale = ref(Number(localStorage.getItem('gbfr.latency.scale') || 100))
const opacity = ref(Number(localStorage.getItem('gbfr.latency.opacity') || 62))
const textOpacity = ref(Number(localStorage.getItem('gbfr.latency.textOpacity') || 100))
const nameDebug = ref([])
const peerDebug = ref([])
const slotDebug = ref({ raw: '', slot: {} })
const message = ref('')
const messageType = ref('')
const confirmKickKey = ref('')
const kickingKey = ref('')

let pollTimer = null
let confirmKickTimer = null

const players = computed(() => snapshot.value.players || [])
const members = computed(() => snapshot.value.members || [])
const connected = computed(() => snapshot.value.ok)
const statusLabel = computed(() => {
  if (!connected.value) return t('latency.status.disconnected')
  if (snapshot.value.source === 'builtin') return t('latency.status.connectedBuiltin')
  if (snapshot.value.source === 'external') return t('latency.status.connectedExternal')
  return t('latency.status.connected')
})
const dataSourceText = computed(() => {
  if (snapshot.value.source === 'builtin') return t('latency.bridge.sourceBuiltin')
  if (snapshot.value.source === 'external') {
    return t('latency.bridge.sourceExternal', { url: snapshot.value.bridgeUrl || '—' })
  }
  if (connected.value && snapshot.value.bridgeUrl) return snapshot.value.bridgeUrl
  return t('latency.bridge.sourceNone')
})
const inParty = computed(() => snapshot.value.ok && snapshot.value.inParty)
const localIsHost = computed(() => Boolean(snapshot.value.localIsHost))
const relayText = computed(() => {
  const rtt = snapshot.value.relayRttMs
  if (!inParty.value || rtt < 0) return t('latency.relay.unknown')
  return t('latency.unitMs', { value: rtt })
})

function hasResolvedName(player) {
  return Boolean(
    (player?.inGameName && player.inGameName.trim()) ||
    (player?.platformName && player.platformName.trim()) ||
    (player?.name && player.name.trim()),
  )
}

const unresolvedNames = computed(
  () => players.value.filter((player) => !hasResolvedName(player)).length,
)

function formatPlayerName(player) {
  const inGame = (player?.inGameName || '').trim()
  const platform = (player?.platformName || '').trim()
  if (inGame && platform) {
    return t('latency.table.nameWithPlatform', { inGame, platform })
  }
  if (inGame) return inGame
  if (platform) return platform
  const fallback = (player?.name || '').trim()
  if (fallback) return fallback
  return ''
}

function displayName(player) {
  return formatPlayerName(player) || t('latency.table.unknownName')
}

function playerTooltip(player) {
  const lines = [displayName(player)]
  const inGame = (player?.inGameName || '').trim()
  const platform = (player?.platformName || '').trim()
  if (inGame) {
    lines.push(`${t('latency.table.inGameName')}: ${inGame}`)
  }
  if (platform) {
    lines.push(`${t('latency.table.platformName')}: ${platform}`)
  }
  if (player?.nameSource) {
    lines.push(`${t('latency.table.source')}: ${nameSourceLabel(player.nameSource)}`)
  }
  return lines.join('\n')
}

function playerRowKey(player, index) {
  if (player?.entityId) return `e:${player.entityId}`
  if (player?.uniqueId) return `u:${player.uniqueId}`
  if (player?.slot >= 0) return `s:${player.slot}`
  return `i:${index}`
}

function memberRowKey(member, index) {
  if (member?.account) return `a:${member.platform || ''}:${member.account}`
  if (member?.slot >= 0) return `s:${member.slot}`
  return `i:${index}`
}

function slotText(player) {
  return player.slot >= 0 ? String(player.slot + 1) : '—'
}

function nameSourceLabel(source) {
  switch (source) {
    case 'self':
      return t('latency.table.sourceSelf')
    case 'leader':
      return t('latency.table.sourceLeader')
    case 'entity':
      return t('latency.table.sourceEntity')
    case 'excluded':
      return t('latency.table.sourceExcluded')
    case 'game':
      return t('latency.table.sourceGame')
    case 'leader+game':
      return t('latency.table.sourceLeaderGame')
    case 'memory':
      return t('latency.table.sourceMemory')
    case 'cache':
      return t('latency.table.sourceCache')
    default:
      return t('latency.table.sourceSlot')
  }
}

function formatState(state) {
  if (!state) return '—'
  if (state === 'connected') return t('latency.status.inParty')
  if (state === 'connecting') return t('latency.status.connecting')
  if (state === 'not_in_room') return t('latency.status.notInParty')
  return state
}

function rttText(rtt) {
  if (rtt < 0) return '—'
  return t('latency.unitMs', { value: rtt })
}

function rttClass(rtt) {
  if (rtt < 0) return 'rtt-none'
  if (rtt < 60) return 'rtt-good'
  if (rtt < 120) return 'rtt-ok'
  if (rtt < 200) return 'rtt-warn'
  return 'rtt-bad'
}

function showMessage(text, type = 'success') {
  message.value = text
  messageType.value = type
  setTimeout(() => {
    if (message.value === text) message.value = ''
  }, 2600)
}

async function refresh() {
  if (loading.value) return
  loading.value = true
  try {
    const next = await LatencySnapshot()
    if (next) snapshot.value = next
  } catch (error) {
    snapshot.value = { ...snapshot.value, ok: false, error: String(error), players: [], members: [] }
  } finally {
    loading.value = false
  }
}

function restartPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  if (autoRefresh.value) {
    pollTimer = setInterval(refresh, 1000)
  }
}

watch(autoRefresh, () => {
  restartPolling()
  if (autoRefresh.value) refresh()
})

watch(scale, (value) => {
  localStorage.setItem('gbfr.latency.scale', String(value))
  LatencyOverlaySetScale(Number(value)).catch(() => {})
})

watch(opacity, (value) => {
  localStorage.setItem('gbfr.latency.opacity', String(value))
  LatencyOverlaySetOpacity(Number(value)).catch(() => {})
})

watch(textOpacity, (value) => {
  localStorage.setItem('gbfr.latency.textOpacity', String(value))
  LatencyOverlaySetTextOpacity(Number(value)).catch(() => {})
})

async function loadNameDebug() {
  try {
    nameDebug.value = (await LatencyMemberDebug()) || []
  } catch {
    nameDebug.value = []
  }
  try {
    peerDebug.value = (await LatencyPeerDebugList()) || []
  } catch {
    peerDebug.value = []
  }
  try {
    slotDebug.value = (await LatencySlotDebugInfo()) || { raw: '', slot: {} }
  } catch {
    slotDebug.value = { raw: '', slot: {} }
  }
}

async function toggleOverlay() {
  if (overlayBusy.value) return
  overlayBusy.value = true
  try {
    const next = !overlayEnabled.value
    await LatencyOverlaySetEnabled(next)
    overlayEnabled.value = next
    showMessage(next ? t('latency.overlay.enable') : t('latency.overlay.disable'))
  } catch (error) {
    showMessage(String(error), 'error')
  } finally {
    overlayBusy.value = false
  }
}

async function resetOverlayPosition() {
  try {
    await LatencyOverlayResetPosition()
    showMessage(t('latency.overlay.reset'))
  } catch (error) {
    showMessage(String(error), 'error')
  }
}

onMounted(() => {
  refresh()
  restartPolling()
  Promise.allSettled([
    LatencyOverlaySetScale(Number(scale.value)),
    LatencyOverlaySetOpacity(Number(opacity.value)),
    LatencyOverlaySetTextOpacity(Number(textOpacity.value)),
  ])
})

function canKickPlayer(player) {
  if (!inParty.value || !localIsHost.value) return false
  if (!player || player.local || player.leader) return false
  return Boolean((player.entityId && player.entityId.trim()) || player.uniqueId)
}

function clearKickConfirm() {
  confirmKickKey.value = ''
  if (confirmKickTimer) {
    clearTimeout(confirmKickTimer)
    confirmKickTimer = null
  }
}

async function handleKickClick(player, index) {
  if (!canKickPlayer(player) || kickingKey.value) return
  const key = playerRowKey(player, index)
  if (confirmKickKey.value !== key) {
    clearKickConfirm()
    confirmKickKey.value = key
    confirmKickTimer = setTimeout(() => {
      if (confirmKickKey.value === key) {
        confirmKickKey.value = ''
      }
      confirmKickTimer = null
    }, 3500)
    return
  }

  clearKickConfirm()
  kickingKey.value = key
  try {
    await LatencyKickPlayer(
      (player.entityId || '').trim(),
      typeof player.slot === 'number' ? player.slot : -1,
      Number(player.uniqueId || 0),
    )
    showMessage(t('latency.kick.sent', { name: displayName(player) }), 'success')
    refresh()
    setTimeout(() => refresh(), 900)
  } catch (error) {
    showMessage(t('latency.kick.failed', { error: String(error) }), 'error')
  } finally {
    kickingKey.value = ''
  }
}

onUnmounted(() => {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  clearKickConfirm()
})
</script>

<template>
  <div class="latency-page">
    <header class="latency-header">
      <div class="headline">
        <h2>{{ t('latency.title') }}</h2>
        <p>{{ t('latency.subtitle') }}</p>
      </div>
      <div class="headline-actions">
        <span class="bridge-chip" :class="connected ? 'chip-ok' : 'chip-off'">
          {{ statusLabel }}
        </span>
        <button class="ghost-btn" :disabled="loading" @click="refresh">
          {{ loading ? t('latency.refreshing') : t('latency.refresh') }}
        </button>
      </div>
    </header>

    <p v-if="message" class="page-message" :class="messageType">{{ message }}</p>

    <section class="status-grid">
      <div class="stat-card">
        <span class="stat-label">{{ t('latency.relay.title') }}</span>
        <strong class="stat-value" :class="rttClass(snapshot.relayRttMs)">{{ relayText }}</strong>
        <span class="stat-hint">{{ inParty ? t('latency.status.inParty') : t('latency.status.notInParty') }}</span>
      </div>
      <div class="stat-card">
        <span class="stat-label">{{ t('latency.relay.region') }}</span>
        <strong class="stat-value">{{ snapshot.region || '—' }}</strong>
        <span class="stat-hint">{{ t('latency.bridge.sourceLabel') }}: {{ dataSourceText }}</span>
      </div>
      <div class="stat-card">
        <span class="stat-label">{{ t('latency.relay.host') }}</span>
        <strong class="stat-value small">
          {{ snapshot.hostName || '—' }}
          <span v-if="snapshot.hostPlatform" class="platform-tag">{{ snapshot.hostPlatform }}</span>
        </strong>
        <span class="stat-hint">{{ t('latency.relay.state') }}: {{ formatState(snapshot.connectionState) }}</span>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head">
        <h3>{{ t('latency.table.name') }}</h3>
        <label class="switch">
          <input v-model="autoRefresh" type="checkbox" />
          <span>{{ t('latency.autoRefresh') }}</span>
        </label>
      </div>

      <table class="latency-table">
        <thead>
          <tr>
            <th class="col-slot">{{ t('latency.table.slot') }}</th>
            <th class="col-name">{{ t('latency.table.name') }}</th>
            <th class="col-rtt">{{ t('latency.table.rtt') }}</th>
            <th class="col-route">{{ t('latency.table.route') }}</th>
            <th class="col-state">{{ t('latency.table.state') }}</th>
            <th class="col-action">{{ t('latency.table.action') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(player, index) in players" :key="playerRowKey(player, index)" :class="{ 'row-local': player.local, 'row-host': player.leader }">
            <td class="col-slot">{{ slotText(player) }}</td>
            <td class="col-name">
              <div class="name-cell">
                <span class="player-name" :class="{ 'name-muted': !hasResolvedName(player) }" :title="playerTooltip(player)">
                  {{ displayName(player) }}
                </span>
                <span v-if="player.leader" class="host-tag">{{ t('latency.table.host') }}</span>
                <span v-if="player.local" class="self-tag">{{ t('latency.table.self') }}</span>
                <span v-if="player.platform" class="platform-tag">{{ player.platform }}</span>
              </div>
            </td>
            <td class="col-rtt"><span :class="rttClass(player.rttMs)">{{ rttText(player.rttMs) }}</span></td>
            <td class="col-route">
              <span v-if="player.local" class="route-chip route-local">
                {{ t('latency.route.local') }}
              </span>
              <span v-else-if="player.state === 'connecting' && player.rttMs < 0" class="route-pending">—</span>
              <span v-else class="route-chip" :class="player.relay ? 'route-relay' : 'route-direct'">
                {{ player.relay ? t('latency.route.relay') : t('latency.route.direct') }}
              </span>
            </td>
            <td class="col-state">{{ formatState(player.state) }}</td>
            <td class="col-action">
              <button
                v-if="canKickPlayer(player)"
                class="kick-btn"
                :class="{ 'kick-confirm': confirmKickKey === playerRowKey(player, index) }"
                :disabled="Boolean(kickingKey)"
                :title="t('latency.kick.tooltip')"
                @click="handleKickClick(player, index)"
              >
                {{
                  kickingKey === playerRowKey(player, index)
                    ? t('latency.kick.kicking')
                    : confirmKickKey === playerRowKey(player, index)
                      ? t('latency.kick.confirm')
                      : t('latency.kick.button')
                }}
              </button>
              <span v-else class="action-none">—</span>
            </td>
          </tr>
          <tr v-if="players.length === 0">
            <td colspan="6" class="empty-row">{{ snapshot.error || t('latency.table.empty') }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="inParty" class="panel-hint">
        {{ localIsHost ? t('latency.kick.hostHint') : t('latency.kick.nonHostHint') }}
      </p>
      <p v-if="unresolvedNames > 0" class="panel-hint warn">
        {{ t('latency.table.nameFallback', { count: unresolvedNames }) }}
      </p>
    </section>

    <section class="panel">
      <div class="panel-head">
        <h3>{{ t('latency.table.roster') }}</h3>
        <span class="panel-meta">{{ snapshot.updatedAt }}</span>
      </div>
      <table class="roster-table">
        <thead>
          <tr>
            <th>{{ t('latency.table.name') }}</th>
            <th>{{ t('latency.table.slot') }}</th>
            <th>Platform</th>
            <th>Account</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(member, index) in members" :key="memberRowKey(member, index)" :class="{ 'row-local': member.local }">
            <td>
              <div class="name-cell">
                <span class="player-name" :title="formatPlayerName(member) || '—'">{{ formatPlayerName(member) || '—' }}</span>
                <span v-if="member.leader" class="host-tag">{{ t('latency.table.host') }}</span>
                <span v-if="member.local" class="self-tag">{{ t('latency.table.self') }}</span>
              </div>
            </td>
            <td>{{ member.slot >= 0 ? member.slot + 1 : '—' }}</td>
            <td class="mono">{{ member.platform || '—' }}</td>
            <td class="mono dim">{{ member.account || '—' }}</td>
          </tr>
          <tr v-if="members.length === 0">
            <td colspan="4" class="empty-row">{{ t('latency.table.nameDebugEmpty') }}</td>
          </tr>
        </tbody>
      </table>
      <p class="panel-hint">{{ t('latency.table.rosterHint') }}</p>
    </section>

    <section class="panel overlay-panel">
      <div class="panel-head">
        <h3>{{ t('latency.overlay.title') }}</h3>
        <div class="overlay-actions">
          <button class="ghost-btn" @click="resetOverlayPosition">{{ t('latency.overlay.reset') }}</button>
          <button class="primary-btn" :disabled="overlayBusy" @click="toggleOverlay">
            {{ overlayEnabled ? t('latency.overlay.disable') : t('latency.overlay.enable') }}
          </button>
        </div>
      </div>
      <div class="slider-row">
        <span class="slider-label">{{ t('latency.overlay.scale') }}</span>
        <input v-model.number="scale" type="range" min="80" max="250" step="10" />
        <span class="slider-value">{{ scale }}%</span>
      </div>
      <div class="slider-row">
        <span class="slider-label">{{ t('latency.overlay.opacity') }}</span>
        <input v-model.number="opacity" type="range" min="0" max="100" step="1" />
        <span class="slider-value">{{ opacity }}%</span>
      </div>
      <div class="slider-row">
        <span class="slider-label">{{ t('latency.overlay.textOpacity') }}</span>
        <input v-model.number="textOpacity" type="range" min="10" max="100" step="1" />
        <span class="slider-value">{{ textOpacity }}%</span>
      </div>
      <p class="panel-hint">{{ t('latency.overlay.hint') }}</p>
      <p class="panel-hint">{{ t('latency.bridge.hint') }}</p>
    </section>

    <section class="panel">
      <details class="name-debug" @toggle="(event) => { if (event.target.open) loadNameDebug() }">
        <summary>{{ t('latency.table.nameDebug') }}</summary>
        <table class="debug-table">
          <tr v-for="(peer, index) in peerDebug" :key="'p' + index">
            <td class="debug-key">{{ peer.entityId }}</td>
            <td class="debug-value">
              uid={{ peer.uniqueId }} rtt={{ peer.rttMs }} local={{ peer.local }} leader={{ peer.leader }} slot={{ peer.slot }} →
              {{ formatPlayerName(peer) || '—' }}
              <template v-if="peer.inGameName || peer.platformName">
                [game={{ peer.inGameName || '—' }}, plat={{ peer.platformName || '—' }}]
              </template>
              ({{ nameSourceLabel(peer.source) }})
            </td>
          </tr>
          <tr>
            <td class="debug-key">{{ t('latency.bridge.sourceLabel') }}</td>
            <td class="debug-value">{{ dataSourceText }} (source={{ snapshot.source || '—' }})</td>
          </tr>
          <tr>
            <td class="debug-key">{{ t('latency.bridge.label') }}</td>
            <td class="debug-value">{{ snapshot.bridgeUrl || '—' }}</td>
          </tr>
          <tr>
            <td class="debug-key">id_container</td>
            <td class="debug-value">{{ slotDebug.raw || '—' }}</td>
          </tr>
          <tr>
            <td class="debug-key">slot → entity</td>
            <td class="debug-value">{{ JSON.stringify(slotDebug.slot) }}</td>
          </tr>
          <tr v-for="(item, index) in nameDebug" :key="index">
            <td class="debug-key">{{ item.key }}</td>
            <td class="debug-value">{{ item.value }}</td>
          </tr>
          <tr v-if="nameDebug.length === 0">
            <td colspan="2" class="debug-empty">{{ t('latency.table.nameDebugEmpty') }}</td>
          </tr>
        </table>
      </details>
    </section>
  </div>
</template>

<style scoped>
.latency-page {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 14px;
  text-align: left;
}
.latency-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.headline h2 {
  margin: 0;
  font-size: 1rem;
  color: #e6f0fa;
  letter-spacing: 0.5px;
}
.headline p {
  margin: 4px 0 0;
  font-size: 0.72rem;
  color: rgba(255, 255, 255, 0.38);
}
.headline-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.bridge-chip {
  font-size: 0.68rem;
  font-weight: 600;
  padding: 3px 10px;
  border-radius: 999px;
  white-space: nowrap;
}
.chip-ok { color: #4ade80; background: rgba(34, 197, 94, 0.15); }
.chip-off { color: #f87171; background: rgba(239, 68, 68, 0.15); }
.ghost-btn {
  padding: 5px 12px;
  border-radius: 8px;
  border: 1px solid rgba(103, 232, 249, 0.3);
  background: rgba(103, 232, 249, 0.08);
  color: #67e8f9;
  font-size: 0.72rem;
  font-weight: 600;
  cursor: pointer;
}
.ghost-btn:disabled { opacity: 0.45; cursor: not-allowed; }
.ghost-btn:not(:disabled):hover { background: rgba(103, 232, 249, 0.18); }

.page-message {
  margin: 0;
  font-size: 0.72rem;
  padding: 6px 12px;
  border-radius: 8px;
}
.page-message.success { color: #4ade80; background: rgba(34, 197, 94, 0.12); }
.page-message.error { color: #f87171; background: rgba(239, 68, 68, 0.12); }

.status-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 10px;
}
.stat-card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 12px 14px;
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.045);
  border: 1px solid rgba(255, 255, 255, 0.07);
}
.stat-label { font-size: 0.68rem; color: rgba(255, 255, 255, 0.4); }
.stat-value { font-size: 1.25rem; color: #e6f0fa; font-variant-numeric: tabular-nums; }
.stat-value.small { font-size: 0.9rem; }
.stat-hint { font-size: 0.64rem; color: rgba(255, 255, 255, 0.3); }

.panel {
  border-radius: 14px;
  background: rgba(255, 255, 255, 0.04);
  border: 1px solid rgba(255, 255, 255, 0.07);
  padding: 12px 14px 14px;
}
.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
}
.panel-head h3 { margin: 0; font-size: 0.82rem; color: rgba(255, 255, 255, 0.72); }
.panel-meta { font-size: 0.66rem; color: rgba(255, 255, 255, 0.3); }
.panel-hint { margin: 8px 0 0; font-size: 0.66rem; color: rgba(255, 255, 255, 0.3); line-height: 1.5; }
.panel-hint.warn { color: rgba(251, 191, 36, 0.75); }
.overlay-actions { display: flex; gap: 8px; }

.switch { display: flex; align-items: center; gap: 6px; font-size: 0.68rem; color: rgba(255, 255, 255, 0.45); cursor: pointer; }
.switch input { accent-color: #67e8f9; }

.latency-table,
.roster-table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: 0.74rem; }
.latency-table th,
.roster-table th {
  text-align: left;
  font-weight: 600;
  font-size: 0.66rem;
  color: rgba(255, 255, 255, 0.35);
  padding: 4px 6px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
}
.latency-table td,
.roster-table td { padding: 6px; border-bottom: 1px solid rgba(255, 255, 255, 0.04); color: rgba(255, 255, 255, 0.72); }
.row-local td { background: rgba(103, 232, 249, 0.06); }
.row-host td { background: rgba(251, 191, 36, 0.05); }
.latency-table .col-slot { width: 48px; text-align: center; color: rgba(255, 255, 255, 0.45); font-variant-numeric: tabular-nums; }
.latency-table .col-rtt { width: 104px; text-align: right; font-variant-numeric: tabular-nums; }
.latency-table .col-route { width: 84px; }
.latency-table .col-state { width: 110px; color: rgba(255, 255, 255, 0.42); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.latency-table .col-action { width: 92px; text-align: right; }
.action-none { color: rgba(255, 255, 255, 0.25); }
.kick-btn {
  padding: 3px 10px;
  border-radius: 7px;
  border: 1px solid rgba(248, 113, 113, 0.35);
  background: rgba(239, 68, 68, 0.1);
  color: #fca5a5;
  font-size: 0.68rem;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  transition: background 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}
.kick-btn:not(:disabled):hover {
  background: rgba(239, 68, 68, 0.22);
  border-color: rgba(248, 113, 113, 0.6);
  color: #fecaca;
}
.kick-btn.kick-confirm {
  background: rgba(239, 68, 68, 0.3);
  border-color: #f87171;
  color: #fff;
}
.kick-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.name-cell { display: flex; align-items: center; gap: 6px; min-width: 0; }
.player-name { color: #e6f0fa; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.player-name.name-muted { color: rgba(255, 255, 255, 0.35); }
.self-tag { flex-shrink: 0; font-size: 0.6rem; padding: 1px 6px; border-radius: 999px; color: #fbbf24; background: rgba(251, 191, 36, 0.14); }
.host-tag { flex-shrink: 0; font-size: 0.6rem; padding: 1px 6px; border-radius: 999px; color: #67e8f9; background: rgba(103, 232, 249, 0.14); }
.platform-tag { flex-shrink: 0; font-size: 0.6rem; color: rgba(255, 255, 255, 0.3); }
.stat-value .platform-tag { margin-left: 6px; }
.mono { font-family: 'Courier New', monospace; font-size: 0.7rem; }
.mono.dim { color: rgba(255, 255, 255, 0.35); }
.route-chip { font-size: 0.62rem; padding: 2px 8px; border-radius: 999px; }
.route-local { color: #67e8f9; background: rgba(103, 232, 249, 0.12); }
.route-relay { color: #fbbf24; background: rgba(251, 191, 36, 0.12); }
.route-direct { color: #4ade80; background: rgba(34, 197, 94, 0.12); }
.route-pending { color: rgba(255, 255, 255, 0.3); }
.empty-row { text-align: center; color: rgba(255, 255, 255, 0.28); padding: 14px 0; }

.rtt-good { color: #7ee787; }
.rtt-ok { color: #67e8f9; }
.rtt-warn { color: #fbbf24; }
.rtt-bad { color: #f87171; }
.rtt-none { color: rgba(255, 255, 255, 0.3); }

.name-debug { font-size: 0.68rem; color: rgba(255, 255, 255, 0.4); }
.name-debug summary { cursor: pointer; }
.debug-table { width: 100%; margin-top: 6px; border-collapse: collapse; font-family: 'Courier New', monospace; }
.debug-table td { padding: 3px 6px; border-bottom: 1px solid rgba(255, 255, 255, 0.05); word-break: break-all; }
.debug-key { color: rgba(103, 232, 249, 0.75); width: 45%; }
.debug-value { color: rgba(255, 255, 255, 0.6); }
.debug-empty { color: rgba(255, 255, 255, 0.25); }

.primary-btn {
  padding: 7px 16px;
  border-radius: 9px;
  border: 1px solid rgba(103, 232, 249, 0.32);
  background: rgba(103, 232, 249, 0.12);
  color: #67e8f9;
  font-size: 0.76rem;
  font-weight: 600;
  cursor: pointer;
}
.primary-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.primary-btn:not(:disabled):hover { background: rgba(103, 232, 249, 0.2); }

.slider-row { display: flex; align-items: center; gap: 10px; margin-top: 10px; }
.slider-label { width: 76px; font-size: 0.68rem; color: rgba(255, 255, 255, 0.42); }
.slider-row input[type='range'] { flex: 1; accent-color: #67e8f9; }
.slider-value { width: 46px; text-align: right; font-size: 0.68rem; color: rgba(255, 255, 255, 0.5); font-variant-numeric: tabular-nums; }
</style>
