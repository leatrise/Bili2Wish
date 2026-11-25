<script setup>
import { ref } from 'vue'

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
    emit('saved', { [field]: result[field] })
  } catch (err) {
    error.value = err.message
  } finally {
    saving.value = false
  }
}

function changeInterest(event) {
  const value = event.target.value
  event.target.value = props.record.interest
  save('interest', value)
}
</script>

<template>
  <div class="mark-controls">
    <span v-if="record.id || record.collectionId">合集标记</span>
    <button class="secondary" :aria-pressed="record.watched" :disabled="saving" @click="save('watched', !record.watched)">
      {{ record.watched ? '已观看 · 标记未观看' : '未观看 · 标记已观看' }}
    </button>
    <label v-if="record.id || record.collectionId || record.gameMatch?.game">游戏兴趣度
      <select class="secondary" :disabled="saving" :value="record.interest" @change="changeInterest">
        <option value="">未标记</option><option value="like">喜欢</option><option value="dislike">不感兴趣</option><option value="owned">已拥有</option>
      </select>
    </label>
    <span v-if="error" role="alert">{{ error }}</span>
  </div>
</template>

<style scoped>
.mark-controls { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin: 12px 0; }
</style>
