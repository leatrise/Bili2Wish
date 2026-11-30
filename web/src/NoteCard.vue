<script setup>
import { onMounted, onUnmounted, ref, useId, watch } from 'vue'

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
let timer
let pending

watch(noteDraft, () => {
  clearTimeout(timer)
  noteError.value = noteMessage.value = ''
  if (noteDraft.value !== savedNote.value) timer = setTimeout(saveNote, 600)
}, { flush: 'sync' })

function saveNote() {
  clearTimeout(timer)
  if (pending) return pending
  if (noteDraft.value === savedNote.value) return Promise.resolve(true)
  savingNote.value = true
  noteError.value = ''
  pending = persistChanges().finally(() => {
    pending = undefined
    savingNote.value = false
  })
  return pending
}

async function persistChanges() {
  try {
    while (noteDraft.value !== savedNote.value) {
      const body = JSON.stringify({ note: noteDraft.value })
      const response = await fetch(props.endpoint, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body,
        keepalive: new Blob([body]).size <= 64 * 1024,
        signal: AbortSignal.timeout(10000),
      })
      const result = await response.json()
      if (!response.ok) throw new Error(result.error || '备注保存失败')
      savedNote.value = result.note
    }
    noteMessage.value = '备注已保存'
    return true
  } catch (err) {
    noteError.value = err.message
    return false
  }
}

async function followLink(event) {
  if (!pending && noteDraft.value === savedNote.value) return
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const link = event.target.closest?.('a[href]')
  if (!link || (link.target && link.target !== '_self') || link.hasAttribute('download')) return
  event.preventDefault()
  const url = link.href
  if (await saveNote()) window.location.assign(url)
}

function onVisibilityChange() {
  if (document.hidden) saveNote()
}

onMounted(() => {
  document.addEventListener('click', followLink)
  document.addEventListener('visibilitychange', onVisibilityChange)
  window.addEventListener('pagehide', saveNote)
})
onUnmounted(() => {
  document.removeEventListener('click', followLink)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  window.removeEventListener('pagehide', saveNote)
  saveNote()
})
</script>

<template>
  <form class="note-card" @submit.prevent="saveNote">
    <label :for="inputId">{{ label }}</label>
    <textarea :id="inputId" v-model="noteDraft" rows="4" @blur="saveNote"></textarea>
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
