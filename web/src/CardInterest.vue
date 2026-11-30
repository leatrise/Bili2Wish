<script setup>
import { ref, watch } from 'vue'
import { interestIcons } from './interestIcons'

const props = defineProps({
  interest: { type: String, required: true },
  save: { type: Function, required: true },
})
const root = ref(null)
const trigger = ref(null)
const open = ref(false)
const saving = ref(false)
const error = ref('')

watch(open, (shown, _, onCleanup) => {
  if (!shown) return
  const dismiss = event => {
    if (!root.value.contains(event.target)) open.value = false
  }
  document.addEventListener('pointerdown', dismiss)
  onCleanup(() => document.removeEventListener('pointerdown', dismiss))
})

function close() {
  open.value = false
  trigger.value?.focus()
}

async function choose(value) {
  if (saving.value) return
  error.value = ''
  if (value === props.interest) return close()
  saving.value = true
  try {
    await props.save(value)
    close()
  } catch (err) {
    error.value = err.message
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div ref="root" class="card-interest" @click.stop
    @pointerenter="($event.pointerType === 'mouse') && (open = true)"
    @pointerleave="($event.pointerType === 'mouse' && !root.contains(root.ownerDocument.activeElement)) && (open = false)"
    @focusout="!root.contains($event.relatedTarget) && (open = false)"
    @keydown.esc.stop.prevent="close">
    <button ref="trigger" type="button" class="interest-icon" :data-interest="interest"
      :aria-label="interestIcons[interest] ? `更改兴趣度，当前为${interestIcons[interest].label}` : '设置兴趣度'" :aria-expanded="open"
      @click="open = true" @keydown.down.prevent="open = true">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="interestIcons[interest]?.path || 'M12 5v14M5 12h14'" /></svg>
    </button>
    <Transition name="interest-rise">
      <div v-if="open" class="interest-popover" role="group" aria-label="选择兴趣度">
        <div class="interest-bar" :aria-busy="saving">
          <button v-for="(icon, value) in interestIcons" :key="value" type="button"
            :aria-label="icon.label" :title="icon.label" :aria-pressed="interest === value"
            :aria-disabled="saving" @click="choose(value)">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="icon.path" /></svg>
          </button>
        </div>
      </div>
    </Transition>
    <small v-if="error" role="alert">{{ error }}</small>
  </div>
</template>

<style scoped>
.card-interest { position: relative; margin-left: auto; }
.interest-on-demand { opacity: 0; pointer-events: none; }
.interest-on-demand:focus-within { opacity: 1; pointer-events: auto; }
@media (hover: hover) {
  .card:hover .interest-on-demand { opacity: 1; pointer-events: auto; }
}
.interest-icon { border: 0; padding: 0; }
svg { width: 18px; height: 18px; fill: none; stroke: currentColor; stroke-width: 2; stroke-linecap: round; stroke-linejoin: round; }
.interest-popover { position: absolute; z-index: 2; right: 0; bottom: 100%; padding-bottom: 4px; }
.interest-bar { display: flex; padding: 4px; border: 1px solid var(--line); border-radius: 24px; background: white; box-shadow: 0 3px 12px #142a4026; }
.interest-bar button { display: grid; place-items: center; width: 32px; height: 32px; padding: 0; border: 0; border-radius: 50%; background: transparent; color: var(--muted); }
.interest-bar button:is(:hover, :focus-visible, [aria-pressed="true"]) { color: var(--blue); background: var(--blue-tint); }
.card-interest small { display: block; color: #94252b; }
.interest-rise-enter-active { transition: opacity .12s, transform .12s; }
.interest-rise-enter-from { opacity: 0; transform: translateY(4px); }
@media (prefers-reduced-motion: reduce) { .interest-rise-enter-active { transition: none; } }
</style>
