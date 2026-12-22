<script setup>
import { computed, onMounted, ref } from 'vue'
import { EquipmentOpen, EquipmentExport, SigilEquipmentCharacters } from '../../wailsjs/go/main/App'
import { GetSigilList, GetTraitList, SelectSigilInputSave, SelectSigilOutputSave } from '../../wailsjs/go/main/SigilGen'
import { GetWrightstoneList, GetTraitList as GetStoneTraits } from '../../wailsjs/go/main/WrightstoneGen'
import SigilMemoryPicker from './SigilMemoryPicker.vue'
import { translate as t } from '../i18n'

const empty = 0x887AE0B0
const busy = ref(false)
const error = ref('')
const path = ref('')
const verified = ref(false)
const characters = ref([])
const character = ref(0)
const view = ref(null)
const draft = ref(null)
const sigils = ref([])
const stones = ref([])
const traits = ref([])
const stoneTraits = ref([])
const choices = computed(() => draft.value?.weapon ? stones.value : sigils.value)
const selected = computed(() => choices.value.find(option => option.hash === draft.value?.hash))

function hex(hash) {
  return '0x' + hash.toString(16).toUpperCase().padStart(8, '0')
}

function options(list) {
  return list.map(option => ({ ...option, hash: parseInt(option.hash, 16) }))
}

async function run(action) {
  busy.value = true
  error.value = ''
  try { await action() } catch (reason) { error.value = String(reason) }
  finally { busy.value = false }
}

onMounted(() => run(async () => {
  characters.value = Object.entries(await SigilEquipmentCharacters())
    .sort((left, right) => left[1].localeCompare(right[1], 'zh-CN'))
  sigils.value = options(await GetSigilList())
  traits.value = options(await GetTraitList())
  stones.value = options(await GetWrightstoneList())
  stoneTraits.value = options(await GetStoneTraits())
}))

function edit(item) {
  draft.value = item ? { ...item, traits: item.traits.map(trait => ({ ...trait })) } : null
}

async function read(slot) {
  view.value = null
  edit(null)
  if (!path.value || !character.value) return
  view.value = await EquipmentOpen(path.value, character.value)
  const items = view.value.items || []
  edit(items.find(item => item.slot === slot) || items[0])
}

async function open() {
  const input = await SelectSigilInputSave()
  if (!input) return
  path.value = input
  verified.value = false
  await read()
}

async function save() {
  const output = await SelectSigilOutputSave(path.value.replace(/\.dat$/i, '-edited.dat'))
  if (!output) return
  const slot = draft.value.slot
  await EquipmentExport(path.value, output, view.value.revision, draft.value)
  path.value = output
  verified.value = true
  await read(slot)
}

function pickItem(option) {
  const item = draft.value
  const primary = (item.weapon ? stoneTraits.value : traits.value)
    .find(trait => trait.internalId === (item.weapon ? option.defaultTraitId : option.primaryTraitId))
  if (!item.weapon) {
    item.level = option.defaultSigilLevel || option.allowedSigilLevels?.at(-1) || 1
    if (!option.supportsSecondaryTrait) item.traits[1] = { hash: empty, level: 0 }
  }
  if (primary) {
    item.traits[0] = { hash: primary.hash, level: option.allowedFirstTraitLevels?.at(-1) || option.firstTraitMaxLevel || primary.maxLevel || 1 }
  }
}

function traitOptions(index) {
  if (draft.value.weapon) return stoneTraits.value
  return index ? [{ hash: empty, displayName: t('equipment.empty') }, ...traits.value] : traits.value
}

function hashName(hash) {
  return view.value?.names?.[hex(hash)] || hex(hash)
}

function label(item) {
  const name = view.value?.names?.[hex(item.hash)]
    || (item.weapon ? stones.value : sigils.value).find(option => option.hash === item.hash)?.displayName
  const prefix = item.weapon ? t('equipment.stone') : t('equipment.slot') + ' ' + item.slot
  return prefix + ' · ' + (name || hex(item.hash))
}
</script>

<template>
  <section class="offline" :aria-busy="busy">
    <p>{{ t('equipment.note') }}</p>
    <div class="bar">
      <button :disabled="busy" @click="run(open)">{{ t('equipment.open') }}</button>
      <select v-model="character" :disabled="busy" :aria-label="t('equipment.choose')" @change="run(read)">
        <option disabled :value="0">{{ t('equipment.choose') }}</option>
        <option v-for="[hash, name] in characters" :key="hash" :value="parseInt(hash, 16)">{{ name }}</option>
      </select>
    </div>
    <p v-if="path" :class="{ verified }">{{ verified ? t('equipment.verified') : '' }}{{ path }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="view && !draft">{{ t('equipment.none') }}</p>
    <template v-if="draft">
      <select :value="draft.slot" :disabled="busy" :aria-label="t('equipment.item')"
        @change="edit(view.items.find(item => item.slot === Number($event.target.value)))">
        <option v-for="item in view.items" :key="item.slot" :value="item.slot">{{ label(item) }}</option>
      </select>
      <div class="line">
        <span>{{ t(draft.weapon ? 'equipment.stone' : 'equipment.item') }}</span>
        <SigilMemoryPicker v-model="draft.hash" :options="choices" :disabled="busy" :placeholder="hashName(draft.hash)" @pick="pickItem" />
        <input v-if="!draft.weapon" v-model.number="draft.level" type="number" min="1" :disabled="busy" aria-label="Lv">
      </div>
      <div v-for="(trait, index) in draft.traits" :key="index" class="line">
        <span>{{ t('equipment.trait') }} {{ index + 1 }}</span>
        <SigilMemoryPicker v-model="trait.hash" :options="traitOptions(index)" :placeholder="hashName(trait.hash)"
          :disabled="busy || (!draft.weapon && (index === 0 || selected?.supportsSecondaryTrait === false))"
          @pick="option => trait.level = option.hash === empty ? 0 : option.maxLevel || 1" />
        <input v-model.number="trait.level" type="number" min="0" :disabled="busy || trait.hash === empty"
          :aria-label="t('equipment.trait') + (index + 1) + ' Lv'">
      </div>
      <button :disabled="busy" @click="run(save)">{{ t('equipment.export') }}</button>
    </template>
  </section>
</template>

<style scoped>
.offline { display:grid; gap:12px; padding:16px; border:1px solid #ffffff21; border-radius:8px; color:#dae7f3; font-size:.84rem; }
.bar { display:flex; gap:10px; flex-wrap:wrap; }
.line { display:grid; grid-template-columns:95px minmax(0, 1fr) 70px; align-items:center; gap:8px; }
button, select, input { font:inherit; border:1px solid #67e8f94d; border-radius:6px; background:#152738; color:inherit; padding:8px; min-width:0; }
button { cursor:pointer; color:#67e8f9; }
p { overflow-wrap:anywhere; margin:0; line-height:1.6; color:#ffffffad; }
.verified { color:#86efac; }
[role="alert"] { color:#fda4af; }
</style>
