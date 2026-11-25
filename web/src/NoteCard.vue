<script setup>
import { onUnmounted, ref, useId } from 'vue'

const props = defineProps({
  label: { type: String, required: true },
  endpoint: { type: String, required: true },
  note: { type: String, default: '' },
})
const noteDraft = ref(props.note)
const savedNote = ref(props.note)
const savingNote = ref(false)
const noteError = ref('')
const noteMessage = ref('')
const inputId = useId()
const controller = new AbortController()
onUnmounted(() => controller.abort())

async function saveNote() {
  savingNote.value = true
  noteError.value = noteMessage.value = ''
  try {
    const response = await fetch(props.endpoint, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ note: noteDraft.value }),
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    })
    const result = await response.json()
    if (!response.ok) throw new Error(result.error || '备注保存失败')
    savedNote.value = result.note
    noteMessage.value = '备注已保存'
  } catch (err) {
    if (!controller.signal.aborted) noteError.value = err.message
  } finally {
    savingNote.value = false
  }
}
</script>

<template>
  <form class="note-card" @submit.prevent="saveNote">
    <label :for="inputId">{{ label }}</label>
    <textarea :id="inputId" v-model="noteDraft" rows="4" :disabled="savingNote" @input="noteMessage = noteError = ''"></textarea>
    <button class="secondary" :disabled="savingNote || noteDraft === savedNote">{{ savingNote ? '保存中…' : '保存备注' }}</button>
    <span v-if="noteMessage" class="muted" role="status">{{ noteMessage }}</span>
    <span v-if="noteError" role="alert">{{ noteError }}</span>
  </form>
</template>

<style scoped>
.note-card { display: grid; gap: 8px; padding: 18px; border: 1px solid var(--line); border-radius: 16px; background: #fff; }
.note-card label { font-weight: 650; }
.note-card textarea { box-sizing: border-box; width: 100%; padding: 10px; border: 1px solid var(--line); border-radius: 8px; resize: vertical; font: inherit; }
.note-card button { justify-self: start; }
</style>
