<script setup>
import { computed, ref } from 'vue'
import { InventoryList, InventorySetOne } from '../../wailsjs/go/main/App'
import { language, translate as t } from '../i18n'

const items = ref([])
const query = ref('')
const selected = ref(null)
const quantity = ref('')
const busy = ref('')
const error = ref('')
const success = ref('')
const nameOf = item => (language.value === 'zh' ? item.nameCn : item.nameEn) || item.hash
const filtered = computed(() => {
  const key = query.value.trim().toLowerCase().replace(/^0x/, '')
  return items.value.filter(item =>
    [item.hash, item.nameCn, item.nameEn].some(text => text.toLowerCase().includes(key)))
})
const canWrite = computed(() => !busy.value && selected.value && !selected.value.readOnly &&
  /^\d{1,3}$/.test(quantity.value) && Number(quantity.value) !== selected.value.quantity)

function select(item) {
  selected.value = item
  quantity.value = item ? String(item.quantity) : ''
  success.value = ''
}

async function refresh() {
  busy.value = 'read'
  error.value = ''
  select(null)
  items.value = []
  try {
    items.value = await InventoryList()
  } catch (err) {
    error.value = String(err)
  } finally {
    busy.value = ''
  }
}

async function apply() {
  if (!canWrite.value) return
  const item = selected.value
  busy.value = 'write'
  success.value = ''
  try {
    const updated = await InventorySetOne(item.hash, item.revision, Number(quantity.value))
    items.value = items.value.map(row => row.hash === updated.hash ? updated : row)
    select(updated)
    success.value = t('inventory.done', { name: nameOf(item), from: item.quantity, to: updated.quantity })
  } catch (err) {
    error.value = String(err)
    items.value = []
    select(null)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <section class="inventory">
    <div class="toolbar">
      <input type="search" v-model="query" :placeholder="t('inventory.search')" :aria-label="t('inventory.search')"
        :disabled="!!busy" @input="select(null)" />
      <button :disabled="!!busy" @click="refresh">
        {{ t(busy === 'read' ? 'inventory.loading' : 'inventory.refresh') }}
      </button>
    </div>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-else-if="!items.length" class="empty">{{ t(busy ? 'inventory.loading' : 'inventory.start') }}</p>
    <div v-else class="columns">
      <div class="list">
        <p v-if="!filtered.length" class="empty">{{ t('inventory.empty') }}</p>
        <button v-for="item in filtered" :key="item.hash" :disabled="!!busy"
          :aria-pressed="selected?.hash === item.hash" @click="select(item)">
          <span>{{ nameOf(item) }}<small>{{ item.hash }} <template v-if="item.readOnly">· {{ t('inventory.readOnly') }}</template></small></span>
          <strong>{{ item.quantity }}</strong>
        </button>
      </div>
      <div class="editor">
        <template v-if="selected">
          <h3>{{ nameOf(selected) }}</h3>
          <small>{{ selected.hash }}</small>
          <p>{{ t('inventory.current') }} <strong>{{ selected.quantity }}</strong></p>
          <p v-if="selected.readOnly" class="hint">{{ t('inventory.overLimit') }}</p>
          <template v-else>
            <label>{{ t('inventory.target') }}
              <input v-model="quantity" type="text" inputmode="numeric" :disabled="!!busy" />
            </label>
            <button :disabled="!canWrite" @click="apply">
              {{ t(busy === 'write' ? 'inventory.writing' : 'inventory.apply') }}
            </button>
          </template>
          <p v-if="success" class="success" role="status">{{ success }}</p>
        </template>
        <p v-else class="empty">{{ t('inventory.select') }}</p>
      </div>
    </div>
    <p class="hint">{{ t('inventory.hint') }}</p>
  </section>
</template>

<style scoped>
.inventory { width:100%; text-align:left; font-size:14px; color:#e2e8f0; }
.toolbar, .columns { display:flex; gap:12px; }
input, button { box-sizing:border-box; border:1px solid #37516c; border-radius:7px; padding:9px 12px; color:inherit; font:inherit; }
input { background:#081829; min-width:0; }
.toolbar input { flex:1; }
button { cursor:pointer; background:#165879; }
button:disabled { opacity:.55; cursor:default; }
button:hover:not(:disabled), .list button[aria-pressed=true] { background:#155575; border-color:#67e8f9; }
.columns { margin-top:12px; height:clamp(290px, calc(100vh - 280px), 650px); }
.list, .editor { flex:1; min-width:0; overflow:auto; background:#0c1d30de; border:1px solid #304961; border-radius:9px; }
.list { flex:1.25; padding:5px; }
.list button { display:flex; justify-content:space-between; align-items:center; gap:8px; width:100%; text-align:left; background:transparent; border-color:transparent; }
.editor { padding:16px; }
h3 { margin:0; font-size:17px; }
strong { color:#67e8f9; font-variant-numeric:tabular-nums; }
small { display:block; font:12px monospace; color:#97afc8; margin-top:3px; }
.editor input, .editor button { display:block; width:100%; margin-top:8px; }
.empty, .hint { color:#aec3d8; line-height:1.55; }
.empty { padding:12px; text-align:center; }
.hint { font-size:13px; margin:12px 0 0; }
.error { color:#fda4af; }
.success { color:#86efac; }
</style>
