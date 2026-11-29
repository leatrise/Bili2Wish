<script setup>
import { ref } from 'vue'
import { interestIcons } from './interestIcons'

const props = defineProps({ record: { type: Object, required: true } })
const emit = defineEmits(['saved'])
const saving = ref(false)
const error = ref('')

async function save(field, value) {
  const { id, uid, bvid } = props.record
  const target = id ? { collectionId: id } : { videos: [{ uid, bvid }] }
  saving.value = true
  error.value = ''
  try {
    const response = await fetch(`/api/videos/${field}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...target, [field]: value }),
      signal: AbortSignal.timeout(10000),
    })
    const result = await response.json()
    if (!response.ok) throw new Error(result.error || '保存失败')
    emit('saved', result)
  } catch (err) {
    error.value = err.message
  } finally {
    saving.value = false
  }
}

</script>

<template>
  <div class="mark-controls">
    <span v-if="record.id || record.collectionId">合集标记</span>
    <button type="button" class="mark-icon" aria-label="已观看" :title="record.watched ? '已观看，点击标记为未观看' : '未观看，点击标记为已观看'" :aria-pressed="!!record.watched" :disabled="saving" @click="save('watched', !record.watched)">
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z" />
        <circle cx="12" cy="12" r="3" />
        <path v-if="!record.watched" d="m3 3 18 18" />
      </svg>
    </button>
    <div v-if="record.id || record.collectionId || record.gameMatch?.game" class="interest-choices" role="group" aria-label="游戏兴趣度">
      <button v-for="(icon, value) in interestIcons" :key="value" type="button" class="mark-icon"
        :aria-label="icon.label" :aria-pressed="record.interest === value" :disabled="saving"
        :title="record.interest === value ? icon.label + '，点击清除兴趣度' : icon.label"
        @click="save('interest', record.interest === value ? '' : value)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="icon.path" /></svg>
      </button>
    </div>
    <span v-if="error" role="alert">{{ error }}</span>
  </div>
</template>

<style scoped>
.mark-controls { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin: 12px 0; }
.interest-choices { display: flex; gap: 4px; border-inline-start: 1px solid #cbd4db; padding-inline-start: 8px; }
.mark-icon { display: grid; place-items: center; width: 38px; height: 38px; padding: 0; border: 1px solid transparent; border-radius: 50%; background: transparent; color: #546473; cursor: pointer; }
.mark-icon:hover { background: var(--blue-tint); }
.mark-icon[aria-pressed="true"] { background: var(--blue-tint); color: var(--blue); border-color: currentColor; }
.mark-icon svg { width: 21px; height: 21px; fill: none; stroke: currentColor; stroke-width: 2; stroke-linecap: round; stroke-linejoin: round; }
</style>
