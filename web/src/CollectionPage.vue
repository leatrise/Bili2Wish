<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import DetailNavigation from './DetailNavigation.vue'
import NoteCard from './NoteCard.vue'
import MarkControls from './MarkControls.vue'
import { listingContext, listingURL, videoDetailURL } from './videoLinks'

const props = defineProps({ id: { type: String, required: true } })
const collection = ref(null)
const memberURL = (item) => listingURL(videoDetailURL(item), listingContext(collection.value.main.uid))
const loading = ref(true)
const error = ref('')
const updatingMain = ref(false)
const selecting = ref(false)
const selected = ref([])
const removing = ref(false)
const renameDialog = ref(null)
const draftTitle = ref('')
const renameError = ref('')
const renaming = ref(false)
const controller = new AbortController()
const title = computed(() => collection.value?.title || `合集 #${props.id}`)
const date = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium' })

async function request(suffix = '', options = {}) {
  const response = await fetch(`/api/video-collections/${props.id}${suffix}`, {
    ...options,
    signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
  })
  const payload = await response.json().catch(() => null)
  if (!response.ok || payload === null) throw new Error(payload?.error || `请求失败（HTTP ${response.status}）`)
  return payload
}

async function load() {
  try {
    collection.value = await request()
    document.title = `${title.value} · Bili2Wish`
  } catch (err) {
    if (!controller.signal.aborted) error.value = err.message
  } finally {
    loading.value = false
  }
}

async function makeMain(item) {
  updatingMain.value = true
  error.value = ''
  try {
    await request('/main', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: item.uid, bvid: item.bvid }),
    })
    await load()
  } catch (err) {
    if (!controller.signal.aborted) error.value = err.message
  } finally {
    updatingMain.value = false
  }
}

function toggleSelection() {
  selected.value = []
  selecting.value = !selecting.value
}

function toggleItem(item) {
  if (!selecting.value || removing.value) return
  selected.value = selected.value.includes(item)
    ? selected.value.filter(member => member !== item)
    : [...selected.value, item]
}

async function removeVideos(items) {
  const group = collection.value
  const message = items.length === group.items.length
    ? '移出后合集将解散，所有视频仍保留在视频库中。确认移出？'
    : `确认从合集中移出 ${items.length} 个视频？`
  if (!window.confirm(message)) return
  removing.value = true
  error.value = ''
  try {
    const result = await request('/remove', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(items.map(({ uid, bvid }) => ({ uid, bvid }))),
    })
    if (result.empty) {
      window.location.replace(listingURL('/', listingContext(group.main.uid)))
      return
    }
    selected.value = []
    selecting.value = false
    await load()
  } catch (err) {
    if (!controller.signal.aborted) error.value = err.message
  } finally {
    removing.value = false
  }
}

function openRename() {
  draftTitle.value = collection.value.title
  renameError.value = ''
  renameDialog.value.showModal()
}

async function renameCollection() {
  renaming.value = true
  renameError.value = ''
  try {
    const result = await request('/title', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title: draftTitle.value.trim() }),
    })
    collection.value.title = result.title
    document.title = `${title.value} · Bili2Wish`
    renameDialog.value.close()
  } catch (err) {
    if (!controller.signal.aborted) renameError.value = err.message
  } finally {
    renaming.value = false
  }
}

onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <header class="topbar">
    <a class="wordmark home-link" href="/"><span class="mark" aria-hidden="true">▶</span>Bili2Wish</a>
    <DetailNavigation :uid="collection?.main.uid" :collection-id="collection ? id : undefined" />
  </header>

  <main class="playlist-page">
    <p v-if="loading" class="notice" role="status">正在加载合集…</p>
    <p v-if="error" class="notice error" role="alert">{{ error }}</p>
    <div v-if="collection" class="playlist-layout">
      <div class="playlist-sidebar">
        <aside class="playlist-overview">
          <a class="playlist-art" :href="memberURL(collection.main)" aria-label="查看主视频详情">
            <span aria-hidden="true">▶</span>
            <img v-if="collection.cover" :key="collection.cover" :src="collection.cover" alt="" referrerpolicy="no-referrer" @error="$event.target.hidden = true" />
          </a>
          <h1>{{ title }}</h1>
          <MarkControls :record="collection" @saved="Object.assign(collection, $event)" />
          <button class="text-button" :disabled="updatingMain || removing" @click="openRename">修改名称</button>
          <p class="muted">{{ collection.items.length }} 个视频</p>
          <a class="primary home-link watch-button" :href="memberURL(collection.main)">查看主视频</a>
        </aside>
        <NoteCard label="合集备注" :note="collection.note" :endpoint="`/api/video-collections/${id}/note`" />
      </div>

      <section aria-label="合集成员">
        <div class="selection-actions">
          <button class="secondary" :disabled="updatingMain || removing" @click="toggleSelection">{{ selecting ? '退出多选' : '多选' }}</button>
          <template v-if="selecting">
            <button class="secondary" :disabled="removing" @click="selected = selected.length === collection.items.length ? [] : [...collection.items]">{{ selected.length === collection.items.length ? '取消全选' : '全选' }}</button>
            <button class="primary" :disabled="removing || !selected.length" @click="removeVideos(selected)">移出所选（{{ selected.length }}）</button>
          </template>
        </div>
        <ol class="playlist-list" aria-label="合集视频">
          <li v-for="(item, index) in collection.items" :key="`${item.uid}:${item.bvid}`" class="playlist-row" @click="toggleItem(item)">
            <input v-if="selecting" v-model="selected" type="checkbox" :value="item" :disabled="removing" :aria-label="`选择 ${item.title}`" @click.stop />
            <span v-else class="playlist-position" aria-hidden="true">{{ index + 1 }}</span>
            <a class="playlist-thumbnail" :href="selecting ? undefined : memberURL(item)" :aria-label="`查看 ${item.title}`">
              <span aria-hidden="true">▶</span>
              <img v-if="item.pic" :src="item.pic" alt="" loading="lazy" referrerpolicy="no-referrer" @error="$event.target.hidden = true" />
              <span v-if="item.length" class="playlist-duration">{{ item.length }}</span>
            </a>
            <div class="playlist-video">
              <a class="playlist-video-title" :href="selecting ? undefined : memberURL(item)">{{ item.title }}</a>
              <p class="muted playlist-meta">
                <span v-if="item.isMain" class="main-label">主视频</span>
                <span>{{ item.author || item.bvid }}</span>
                <time v-if="item.created">{{ date.format(new Date(item.created * 1000)) }}</time>
              </p>
            </div>
            <div v-if="!selecting" class="playlist-action">
              <button v-if="!item.isMain && item.available" class="text-button" :disabled="updatingMain || removing" @click="makeMain(item)">设为主视频</button>
              <button class="text-button" :disabled="updatingMain || removing" @click="removeVideos([item])">移出合集</button>
            </div>
          </li>
        </ol>
      </section>
    </div>
  </main>

  <dialog ref="renameDialog" aria-labelledby="rename-heading" @cancel="renaming && $event.preventDefault()">
    <form class="dialog-form" @submit.prevent="renameCollection">
      <h2 id="rename-heading">修改合集名称</h2>
      <label for="collection-name">合集名称</label>
      <input id="collection-name" v-model="draftTitle" required autofocus :disabled="renaming" />
      <p v-if="renameError" class="notice error" role="alert">{{ renameError }}</p>
      <div class="rename-actions">
        <button type="submit" class="primary" :disabled="renaming || !draftTitle.trim()">{{ renaming ? '保存中…' : '保存' }}</button>
        <button type="button" class="secondary" :disabled="renaming" @click="renameDialog.close()">取消</button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.home-link { text-decoration: none; }
.playlist-page { max-width: 1500px; margin: 0 auto; padding: 32px clamp(16px, 5vw, 66px) 48px; }
.playlist-layout { display: grid; grid-template-columns: minmax(245px, 345px) minmax(0, 1fr); align-items: start; gap: clamp(20px, 4vw, 52px); }
.playlist-sidebar { display: grid; gap: 16px; }
.playlist-overview { padding: 18px; border: 1px solid var(--line); border-radius: 16px; background: #fff; }
.playlist-overview h1 { margin: 18px 0 8px; font-size: clamp(24px, 3vw, 36px); overflow-wrap: anywhere; }
.playlist-art, .playlist-thumbnail { position: relative; display: grid; place-items: center; aspect-ratio: 16 / 9; overflow: hidden; border-radius: 10px; background: var(--blue-tint); color: var(--blue); text-decoration: none; }
.playlist-art img, .playlist-thumbnail img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
.watch-button { display: inline-block; margin-top: 18px; }
.rename-actions { display: flex; gap: 8px; }
.playlist-list { margin: 0; padding: 0; list-style: none; min-width: 0; }
.playlist-row { display: grid; grid-template-columns: 24px minmax(95px, 160px) minmax(0, 1fr) auto; gap: 14px; align-items: center; padding: 12px 0; border-bottom: 1px solid var(--line); }
.playlist-row:first-child { padding-top: 0; }
.playlist-position { color: var(--muted); text-align: center; font-size: 13px; font-variant-numeric: tabular-nums; }
.playlist-duration { position: absolute; bottom: 5px; right: 5px; background: #192633; color: white; padding: 2px 5px; border-radius: 4px; font-size: 12px; }
.playlist-video-title { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; font-weight: 650; text-decoration: none; }
.playlist-video-title:hover { color: var(--blue); }
.playlist-meta { display: flex; flex-wrap: wrap; gap: 6px 12px; margin-top: 6px; }
.main-label { color: var(--blue); font-weight: 650; }
.playlist-action { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
.playlist-action button { white-space: nowrap; }

@media (max-width: 780px) {
  .playlist-layout { grid-template-columns: minmax(0, 1fr); }
  .playlist-art { max-width: 400px; }
}
@media (max-width: 520px) {
  .playlist-row { grid-template-columns: 17px minmax(90px, 112px) minmax(0, 1fr); gap: 6px 10px; }
  .playlist-action { grid-column: 3; justify-self: start; }
}
</style>
