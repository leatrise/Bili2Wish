<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { interestIcons } from './interestIcons'
import { libraryItemURL, listingURL, videoDetailURL } from './videoLinks'

const creators = ref([])
const uid = ref('')
const aiConfigured = ref(false)
const connection = ref('connecting')
const connectionError = ref('')
const queue = ref(null)
const queueUpdating = ref(false)
const queueError = ref('')
const importInput = ref(null)
const creatorImportInput = ref(null)
const creatorImportUID = ref('')
const importDialog = ref(null)
const pendingImport = ref(null)
const importing = ref(false)
const importError = ref('')
const importMessage = ref('')
const syncError = ref('')
const listError = ref('')
const listLoading = ref(false)
const syncStarting = ref(false)
const creatorDialog = ref(null)
const newCreatorUID = ref('')
const newCreatorLabel = ref('')
const creatorError = ref('')
const addingCreator = ref(false)
const search = ref('')
const query = ref('')
const listedQuery = ref('')
const listing = ref({ items: [], page: 1, pages: 1, count: 0 })
const creator = computed(() => creators.value.find((entry) => entry.uid === uid.value))
const statusLabel = { idle: '待同步', queued: '排队中', running: '同步中', paused: '同步已暂停', ready: '已同步', error: '同步失败' }
const syncButtonLabel = { queued: '已加入队列', running: '正在同步', paused: '同步已暂停' }
const mergeSelection = ref([])
const multiSelect = ref(false)
const selectingAll = ref(false)
const savingWatched = ref(false)
const watchMessage = ref('')
function chooseWatchStatus(event) {
  const value = event.target.value
  event.target.value = ''
  markSelected(value)
}

async function markSelected(value) {
  savingWatched.value = true
  selectionError.value = watchMessage.value = ''
  const videos = mergeSelection.value.map(decodeSelection)
  try {
    if (value === 'watched' || value === 'unwatched') {
    const watched = value === 'watched'
    await request('/videos/watched', {method: 'PUT', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ videos, watched })})
    watchMessage.value = `所选视频及所属合集已标记为${watched ? '已观看' : '未观看'}`
    } else {
      const { watched } = await request('/videos/interest', {method:'PUT', headers:{'Content-Type':'application/json'}, body:JSON.stringify({videos, interest:value === 'clear' ? '' : value})})
      watchMessage.value = watched ? '已更新兴趣度，并将所选视频及所属合集标记为已观看' : '已清除所选项目的兴趣度'
    }
  } catch (err) { selectionError.value = err.message }
  finally { savingWatched.value = false }
}
const selectionError = ref('')
const selectedIDs = computed(() => new Set(mergeSelection.value))
const pageSelected = computed(() => listing.value.items.length > 0 && listing.value.items.every((item) => selectedIDs.value.has(selectionKey(item))))
const mergeDialog = ref(null)
const targetUID = ref('')
const targetBVID = ref('')
const grouping = ref(false)
const collectionTitle = ref('')
const mergeError = ref('')
const merging = ref(false)
const changingMain = ref(false)
const mainChangeError = ref('')
const collectionDialog = ref(null)
const openedCollection = ref(null)
const collectionError = ref('')
let collectionRequest

const dialog = ref(null)
const selected = ref(null)
const result = ref(null)
const analysisError = ref('')
const analyzing = ref(false)
let analysisRequest
let currentPage = 1
let listRequest
let selectAllRequest
let pollTimer
let polling = false
let creatorsRevision = 0
let queueRevision = 0

const date = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium' })
const dateTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short' })
const label = (entry) => entry.label || entry.name || '昵称暂不可用'
const listedDetailURL = (item) => listingURL(libraryItemURL(item), {
  uid: uid.value, search: listedQuery.value, page: listing.value.page,
})
const selectionKey = (item) => `${item.uid || uid.value}:${item.bvid}`
const decodeSelection = (key) => ({ uid: key.slice(0, key.indexOf(':')), bvid: key.slice(key.indexOf(':') + 1) })

async function request(path, options = {}) {
  const response = await fetch(`/api${path}`, { signal: AbortSignal.timeout(10000), ...options })
  const payload = await response.json().catch(() => null)
  if (!response.ok || payload === null) {
    throw new Error(payload?.error || `服务请求失败（HTTP ${response.status}）`)
  }
  return payload
}

async function refreshCreators() {
  if (polling) return
  polling = true
  const creatorsVersion = creatorsRevision
  const revision = queueRevision
  try {
    const [entries, health, queueStatus] = await Promise.all([request('/creators'), request('/health'), request('/queue')])
    aiConfigured.value = health.aiConfigured
    if (!queueUpdating.value && revision === queueRevision) queue.value = queueStatus
    connection.value = 'ready'
    connectionError.value = ''
    if (creatorsVersion === creatorsRevision) {
      const previousSync = creator.value?.syncedAt
      creators.value = entries
      if (!creator.value && entries.length) {
        restoreLocation()
      } else if (creator.value?.syncedAt !== previousSync) {
        loadVideos(currentPage)
      }
    }
  } catch (error) {
    connection.value = 'error'
    connectionError.value = error.message
  } finally {
    polling = false
  }
}

function openCreatorDialog() {
  newCreatorUID.value = newCreatorLabel.value = creatorError.value = ''
  creatorDialog.value.showModal()
}

async function addCreator() {
  if (addingCreator.value) return
  addingCreator.value = true
  creatorError.value = ''
  try {
    const entry = await request('/creators', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: newCreatorUID.value.trim(), label: newCreatorLabel.value.trim() }),
    })
    creatorsRevision++
    if (!creators.value.some((creator) => creator.uid === entry.uid)) creators.value.push(entry)
    selectCreator(entry.uid)
    creatorDialog.value.close()
  } catch (error) {
    creatorError.value = error.message
  } finally {
    addingCreator.value = false
  }
}

async function toggleQueue() {
  if (!queue.value || queueUpdating.value) return
  queueError.value = ''
  queueUpdating.value = true
  try {
    queue.value = await request('/queue', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paused: !queue.value.paused }),
    })
  } catch (error) {
    queueError.value = error.message
  } finally {
    queueRevision++
    queueUpdating.value = false
  }
  refreshCreators()
}

function startCreatorImport() {
  creatorImportUID.value = creator.value.uid
  creatorImportInput.value.click()
}

function chooseImportFile(event, targetCreatorUID = '') {
  const file = event.target.files[0]
  event.target.value = ''
  if (!file || importing.value) return
  pendingImport.value = { file, targetCreatorUID }
  importDialog.value.showModal()
}

async function importVideos(mode) {
  if (!pendingImport.value || importing.value) return
  const { file, targetCreatorUID } = pendingImport.value
  importDialog.value.close()
  importing.value = true
  importError.value = ''
  importMessage.value = ''
  try {
    const params = new URLSearchParams({ mode })
    if (targetCreatorUID) params.set('uid', targetCreatorUID)
    const result = await request(`/videos/import?${params}`, {
      method: 'POST',
      headers: { 'Content-Type': 'text/csv' },
      body: file,
      signal: AbortSignal.timeout(90000),
    })
    importMessage.value = targetCreatorUID && !result.imported
      ? 'CSV 中没有与所选 UP 主匹配的视频。'
      : `已导入 ${result.imported} 条视频。`
  } catch (error) {
    importError.value = error.message
  } finally {
    importing.value = false
  }
  refreshCreators()
}

function writeLocation(replace = false) {
  const url = new URL(window.location.href)
  url.searchParams.set('uid', uid.value)
  if (query.value) url.searchParams.set('search', query.value)
  else url.searchParams.delete('search')
  url.searchParams.delete('page')
  if (currentPage > 1) url.searchParams.append('page', String(currentPage))
  if (url.href === window.location.href) return
  if (replace) history.replaceState(history.state, '', url)
  else history.pushState(null, '', url)
}

function restoreLocation() {
  if (!creators.value.length) return
  const params = new URLSearchParams(window.location.search)
  const entry = creators.value.find(item => item.uid === params.get('uid')) || creators.value[0]
  const rawPage = params.get('page') || ''
  const page = Number(rawPage)
  selectCreator(entry.uid, (params.get('search') || '').trim(),
    /^[1-9]\d*$/.test(rawPage) && Number.isSafeInteger(page) ? page : 1, true)
}

function selectCreator(nextUID, term = '', page = 1, replace = false) {
  cancelSearchSelection()
  uid.value = nextUID
  mergeSelection.value = []
  search.value = term
  query.value = term
  syncError.value = ''
  listing.value = { items: [], page: 1, pages: 1, count: 0 }
  navigatePage(page, replace)
}

function toggleMultiSelect() {
  if (multiSelect.value) {
    cancelSearchSelection()
    mergeSelection.value = []
  }
  multiSelect.value = !multiSelect.value
}

function toggleCardSelection(item) {
  if (!multiSelect.value) return
  const key = selectionKey(item)
  mergeSelection.value = selectedIDs.value.has(key)
    ? mergeSelection.value.filter((id) => id !== key)
    : [...mergeSelection.value, key]
}

function togglePageSelection() {
  const pageIDs = new Set(listing.value.items.map(selectionKey))
  mergeSelection.value = pageSelected.value
    ? mergeSelection.value.filter((bvid) => !pageIDs.has(bvid))
    : [...new Set([...mergeSelection.value, ...pageIDs])]
}

function cancelSearchSelection() {
  selectAllRequest?.abort()
  selectAllRequest = null
  selectingAll.value = false
  selectionError.value = ''
}

async function selectSearchResults() {
  const controller = new AbortController()
  selectAllRequest = controller
  selectingAll.value = true
  selectionError.value = ''
  try {
    const params = new URLSearchParams({ q: query.value, keys: '1' })
    const keys = await request(`/creators/${uid.value}/video-ids?${params}`, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    })
    if (selectAllRequest === controller) mergeSelection.value = [...new Set([...mergeSelection.value, ...keys.map(selectionKey)])]
  } catch (error) {
    if (!controller.signal.aborted) selectionError.value = error.message
  } finally {
    if (selectAllRequest === controller) {
      selectAllRequest = null
      selectingAll.value = false
    }
  }
}

function openMerge(groupSelected = false) {
  grouping.value = groupSelected
  collectionTitle.value = ''
  targetUID.value = uid.value
  targetBVID.value = ''
  mergeError.value = ''
  mergeDialog.value.showModal()
}

async function mergeVideos() {
  merging.value = true
  mergeError.value = ''
  try {
    const sources = mergeSelection.value.map(decodeSelection)
    const body = grouping.value
      ? { target: sources[0], sources: sources.slice(1), title: collectionTitle.value.trim() }
      : { sources, target: { uid: targetUID.value, bvid: targetBVID.value.trim() } }
    await request('/videos/merge', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
    toggleMultiSelect()
    mergeDialog.value.close()
    await loadVideos(currentPage)
  } catch (error) {
    mergeError.value = error.message
  } finally {
    merging.value = false
  }
}

async function makeMainVideo(item) {
  changingMain.value = true
  mainChangeError.value = ''
  try {
    await request(`/video-collections/${item.collectionId}/main`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: item.uid || uid.value, bvid: item.bvid }),
    })
    await loadVideos(currentPage)
    if (collectionDialog.value.open) await loadCollection(item.collectionId)
  } catch (error) {
    mainChangeError.value = error.message
  } finally {
    changingMain.value = false
  }
}

function openCollection(item) {
  mainChangeError.value = ''
  collectionDialog.value.showModal()
  loadCollection(item.collectionId)
}

async function loadCollection(id) {
  collectionRequest?.abort()
  const controller = new AbortController()
  collectionRequest = controller
  openedCollection.value = null
  collectionError.value = ''
  try {
    const collection = await request(`/video-collections/${id}`, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    })
    if (!controller.signal.aborted) openedCollection.value = collection
  } catch (error) {
    if (!controller.signal.aborted) collectionError.value = error.message
  }
}

function navigatePage(page, replace = false) {
  currentPage = page
  writeLocation(replace)
  loadVideos(page)
}

async function loadVideos(page) {
  listRequest?.abort()
  const controller = new AbortController()
  listRequest = controller
  listLoading.value = true
  listError.value = ''
  const params = new URLSearchParams({ page, q: query.value, grouped: '1' })
  try {
    const data = await request(`/creators/${uid.value}/videos?${params}`, {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]),
    })
    if (listRequest === controller) {
      listing.value = data
      listedQuery.value = params.get('q')
      if (data.page !== currentPage) {
        currentPage = data.page
        writeLocation(true)
      }
    }
  } catch (error) {
    if (!controller.signal.aborted) listError.value = error.message
  } finally {
    if (listRequest === controller) listLoading.value = false
  }
}

async function syncCreator() {
  syncError.value = ''
  syncStarting.value = true
  try {
    await request(`/creators/${uid.value}/sync`, { method: 'POST' })
    await refreshCreators()
  } catch (error) {
    syncError.value = error.message
  } finally {
    syncStarting.value = false
  }
}

function filterVideos() {
  cancelSearchSelection()
  query.value = search.value.trim()
  navigatePage(1)
}

function openAnalysis(item) {
  selected.value = { ...item, uid: item.uid || uid.value }
  result.value = null
  analysisError.value = ''
  dialog.value.showModal()
}

function closeAnalysis() {
  analysisRequest?.abort()
  analyzing.value = false
  selected.value = null
}

async function analyze() {
  if (!selected.value || analyzing.value) return
  const controller = new AbortController()
  analysisRequest = controller
  analyzing.value = true
  result.value = null
  analysisError.value = ''
  try {
    const data = await request('/analyze', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: selected.value.uid, bvid: selected.value.bvid }),
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(100000)]),
    })
    if (!controller.signal.aborted) result.value = data
  } catch (error) {
    if (!controller.signal.aborted) analysisError.value = error.message
  } finally {
    if (analysisRequest === controller) analyzing.value = false
  }
}

onMounted(() => {
  window.addEventListener('popstate', restoreLocation)
  refreshCreators()
  pollTimer = window.setInterval(refreshCreators, 2500)
})

onUnmounted(() => {
  window.removeEventListener('popstate', restoreLocation)
  window.clearInterval(pollTimer)
  listRequest?.abort()
  selectAllRequest?.abort()
  collectionRequest?.abort()
  analysisRequest?.abort()
})
</script>

<template>
  <header class="topbar">
    <div class="wordmark"><span class="mark" aria-hidden="true">▶</span> Bili2Wish</div>
    <div class="topbar-controls">
      <button class="secondary" :disabled="importing || connection !== 'ready'" @click="importInput.click()">
        {{ importing ? '正在导入…' : '导入视频数据' }}
      </button>
      <input ref="importInput" type="file" accept=".csv,text/csv" hidden @change="chooseImportFile" />
      <input ref="creatorImportInput" type="file" accept=".csv,text/csv" hidden @change="creatorImportUID && chooseImportFile($event, creatorImportUID)" />
      <a class="secondary export-link" href="/api/videos/export" download>导出视频数据</a>
      <span class="service-status" :class="{ enabled: aiConfigured }">
        AI {{ aiConfigured ? '已配置' : '未配置' }}
      </span>
      <template v-if="queue">
        <span class="muted" role="status">{{ queue.paused ? '队列已暂停' : '队列已启用' }} · {{ queue.pending }} 项等待</span>
        <button class="secondary" :disabled="queueUpdating || connection !== 'ready'" @click="toggleQueue">
          {{ queue.paused ? '继续队列' : '暂停队列' }}
        </button>
      </template>
    </div>
  </header>

  <div class="layout">
    <aside class="sidebar">
      <div class="sidebar-heading">
        <h2>UP 主</h2>
        <button class="secondary" :disabled="connection !== 'ready'" @click="openCreatorDialog">添加 UP 主</button>
      </div>
      <nav aria-label="已配置的 UP 主">
        <button v-for="entry in creators" :key="entry.uid" class="creator" :class="{ selected: uid === entry.uid }"
          :aria-current="uid === entry.uid ? 'true' : undefined" @click="selectCreator(entry.uid)">
          <span class="creator-icon" aria-hidden="true">{{ [...label(entry)][0] }}</span>
          <span class="creator-name"><strong :title="entry.label || entry.name || `UID ${entry.uid}`">{{ label(entry) }}</strong><small>{{ statusLabel[entry.status] }}</small></span>
          <span class="creator-count">{{ entry.count }}</span>
        </button>
      </nav>
    </aside>

    <main>
      <div class="heading">
        <div>
          <h1>{{ creator ? label(creator) : '视频库' }}</h1>
          <p v-if="creator" class="muted">
            {{ creator.count.toLocaleString() }} 个视频<span v-if="creator.syncedAt"> · 更新于 {{ dateTime.format(new Date(creator.syncedAt)) }}</span>
          </p>
        </div>
        <div v-if="creator" class="heading-actions">
          <button class="secondary" :disabled="importing || connection !== 'ready'" @click="startCreatorImport">导入本 UP 主</button>
          <a class="secondary export-link" :href="`/api/videos/export?uid=${encodeURIComponent(creator.uid)}`" download>导出本 UP 主</a>
          <button v-if="creator.count || multiSelect" class="secondary selection-toggle" :aria-pressed="multiSelect" @click="toggleMultiSelect">{{ multiSelect ? '退出多选' : '多选' }}</button>
          <button class="primary" :disabled="syncStarting || connection !== 'ready' || Boolean(syncButtonLabel[creator.status])" @click="syncCreator">
            <span aria-hidden="true">↻</span> {{ syncButtonLabel[creator.status] ?? '同步投稿' }}
          </button>
        </div>
      </div>

      <div v-if="creator && multiSelect" class="selection-actions">
        <button class="secondary" :disabled="listLoading || listError || selectingAll || !listing.items.length" @click="togglePageSelection">{{ pageSelected ? '取消本页全选' : '本页全选' }}</button>
        <button v-if="query" class="secondary" :disabled="listLoading || listError || selectingAll || !listing.count" @click="selectSearchResults">{{ selectingAll ? '正在选择…' : '选择全部搜索结果' }}</button>
        <select class="secondary" aria-label="标记为" :disabled="!mergeSelection.length || savingWatched || selectingAll" @change="chooseWatchStatus">
          <option value="" disabled selected>标记为</option>
          <option value="watched">已观看</option>
          <option value="unwatched">未观看</option>
          <optgroup label="游戏兴趣度"><option v-for="(icon, value) in interestIcons" :key="value" :value="value">{{ icon.label }}</option><option value="clear">清除兴趣度</option></optgroup>
        </select>
        <button v-if="mergeSelection.length > 1" class="primary" :disabled="selectingAll" @click="openMerge(true)">编组（{{ mergeSelection.length }}）</button>
        <button v-if="mergeSelection.length" class="secondary" :disabled="selectingAll" @click="openMerge()">合并到已有视频</button>
      </div>

      <p v-if="connectionError" class="notice error" role="alert">连接后端失败。{{ connectionError }}</p>
      <p v-if="queueError" class="notice error" role="alert">{{ queueError }}</p>
      <p v-if="importError" class="notice error" role="alert">{{ importError }}</p>
      <p v-if="mainChangeError" class="notice error" role="alert">{{ mainChangeError }}</p>
      <p v-if="multiSelect && watchMessage" class="notice" role="status">{{ watchMessage }}</p>
      <p v-if="selectionError" class="notice error" role="alert">{{ selectionError }}</p>
      <p v-if="importMessage" class="notice" role="status">{{ importMessage }}</p>
      <p v-if="syncError || creator?.error" class="notice error" role="alert">{{ syncError || creator.error }}</p>
      <div v-if="creator?.status === 'running' || creator?.status === 'paused'" class="notice progress" role="status">
        <span>
          <template v-if="creator.status === 'paused'">同步已暂停<span v-if="creator.total != null"> · </span></template>
          <template v-if="creator.total != null">
            <template v-if="creator.count">已读取 {{ creator.fetched }} 个新视频 · 预计待同步总数 {{ creator.total }} 个</template>
            <template v-else>已读取 {{ creator.fetched }} / {{ creator.total }} 个视频</template>
          </template>
          <template v-else-if="creator.status === 'running'">正在读取投稿列表…</template>
        </span>
        <progress :value="creator.total ? Math.min(creator.fetched, creator.total) : creator.status === 'paused' ? 0 : null" :max="creator.total || 1" />
      </div>

      <div v-if="connection === 'connecting' && !creator" class="empty" role="status">正在连接后端…</div>
      <div v-else-if="!creator && connection === 'ready'" class="empty">
        <span class="empty-icon" aria-hidden="true">▶</span>
        <h2>暂无 UP 主</h2>
        <p>添加 UP 主后，点击「同步投稿」采集视频。</p>
      </div>

      <template v-if="creator">
        <form v-if="creator.count" class="search" @submit.prevent="filterVideos">
          <input v-model="search" placeholder="搜索视频、合集或 BV 号" aria-label="搜索视频、合集或 BV 号" type="search" />
          <button class="secondary">搜索</button>
        </form>
        <p v-if="listError" class="notice error" role="alert">{{ listError }} <button class="text-button" @click="loadVideos(currentPage)">重试</button></p>
        <div v-else-if="listLoading && !listing.items.length" class="empty" role="status">正在加载视频…</div>
        <div v-else-if="!listing.items.length" class="empty">
          <span class="empty-icon" aria-hidden="true">▶</span>
          <h2>{{ query ? '没有匹配的视频' : creator.syncedAt ? '没有公开视频' : '投稿列表为空' }}</h2>
          <p v-if="!creator.syncedAt && creator.status === 'idle'">同步后，即可选取视频，根据标题识别游戏。</p>
        </div>
        <div v-else class="grid" :class="{ 'grid-selecting': multiSelect }" :aria-busy="listLoading">
          <article v-for="item in listing.items" :key="selectionKey(item)" class="card" :class="{ 'card-selected': multiSelect && selectedIDs.has(selectionKey(item)) }" @click="toggleCardSelection(item)">
            <a class="cover" :href="multiSelect ? undefined : listedDetailURL(item)" :aria-label="multiSelect ? undefined : item.collectionSize ? `查看合集 ${item.collectionTitle || item.title}` : `查看 ${item.title}`">
              <span aria-hidden="true">▶</span>
              <img v-if="item.pic" :src="item.pic" alt="" loading="lazy" referrerpolicy="no-referrer" @error="$event.target.hidden = true" />
              <small v-if="item.collectionSize">合集 · {{ item.collectionSize }} 个视频</small>
              <small v-else-if="item.length">{{ item.length }}</small>
            </a>
            <div class="card-body">
              <a class="video-title" :class="{ 'collection-title': item.collectionSize }" :href="multiSelect ? undefined : listedDetailURL(item)">{{ item.collectionSize ? item.collectionTitle || item.title : item.title }}</a>
              <span class="muted">{{ item.collectionSize ? '主视频 ' : '' }}{{ item.mergedInto && item.collectionSize ? item.mergedInto.bvid : item.bvid }}</span>
              <button v-if="multiSelect && item.collectionSize" class="text-button collection-members-button" @click.stop="openCollection(item)">查看成员</button>
              <div v-if="item.collectionId && !item.collectionSize" class="muted">
                <span>{{ item.collectionTitle || `集合 #${item.collectionId}` }}</span>
                <span v-if="item.mergedInto"> · 已合并到 <a :href="multiSelect ? undefined : videoDetailURL(item.mergedInto)">{{ item.mergedInto.bvid }}</a></span>
                <span v-else> · 主视频</span>
                <div v-if="item.mergedInto"><button class="text-button" :disabled="changingMain" @click.stop="makeMainVideo(item)">设为主视频</button></div>
              </div>
              <div class="card-footer">
                <label v-if="multiSelect" class="muted" @click.stop><input v-model="mergeSelection" type="checkbox" :value="selectionKey(item)" :aria-label="`选择 ${item.collectionTitle || item.title}`" /> 选择</label>
                <time v-if="item.created">{{ date.format(new Date(item.created * 1000)) }}</time>
                <button class="text-button" @click.stop="openAnalysis(item)">识别游戏</button>
              </div>
            </div>
            <span class="card-selection-badge" aria-hidden="true"></span>
          </article>
        </div>
        <nav v-if="listing.pages > 1" class="pagination" aria-label="视频分页">
          <button class="secondary" :disabled="listing.page === 1 || listLoading" @click="navigatePage(listing.page - 1)">上一页</button>
          <span>{{ listing.page }} / {{ listing.pages }} 页</span>
          <button class="secondary" :disabled="listing.page === listing.pages || listLoading" @click="navigatePage(listing.page + 1)">下一页</button>
        </nav>
      </template>
    </main>
  </div>

  <dialog ref="importDialog" aria-labelledby="import-title" @close="pendingImport = null">
    <div class="dialog-body">
      <div class="dialog-heading">
        <h2 id="import-title">选择导入方式</h2>
        <form method="dialog"><button class="secondary" autofocus>取消</button></form>
      </div>
      <div v-if="pendingImport" class="dialog-form">
        <p class="muted">{{ pendingImport.file.name }} · {{ pendingImport.targetCreatorUID ? `UID ${pendingImport.targetCreatorUID}` : '按 CSV 中的 UP 主导入' }}</p>
        <p><strong>覆盖</strong>按 CSV 更新视频的编组，表中标为未编组的视频会退出原编组。</p>
        <p><strong>兼容</strong>保留已有编组，给未编组的视频补充 CSV 中的编组。</p>
        <p>覆盖导入会按 CSV 中的备注列更新视频和合集备注，空值会清除备注。兼容导入保留已有合集的备注，仅补充缺失的视频备注。</p>
        <div class="heading-actions">
          <button class="secondary" @click="importVideos('compatible')">兼容导入</button>
          <button class="primary" @click="importVideos('overwrite')">覆盖导入</button>
        </div>
      </div>
    </div>
  </dialog>

  <dialog ref="creatorDialog" aria-labelledby="add-creator-title" @cancel="addingCreator && $event.preventDefault()">
    <div class="dialog-body">
      <div class="dialog-heading">
        <h2 id="add-creator-title">添加 UP 主</h2>
        <button type="button" class="secondary" :disabled="addingCreator" @click="creatorDialog.close()">关闭</button>
      </div>
      <form class="dialog-form" @submit.prevent="addCreator">
        <label for="new-creator-uid">B 站 UID 或空间链接</label>
        <input id="new-creator-uid" v-model="newCreatorUID" autocapitalize="off" spellcheck="false" maxlength="512"
          placeholder="https://space.bilibili.com/123456" required autofocus :disabled="addingCreator" />
        <label for="new-creator-label">显示名称（可选）</label>
        <input id="new-creator-label" v-model="newCreatorLabel" maxlength="100" placeholder="默认使用 B 站昵称" :disabled="addingCreator" />
        <button class="primary" :disabled="addingCreator || !newCreatorUID.trim()">{{ addingCreator ? '正在添加…' : '确认添加' }}</button>
      </form>
      <p v-if="creatorError" class="notice error" role="alert">{{ creatorError }}</p>
    </div>
  </dialog>

  <dialog ref="mergeDialog" aria-labelledby="merge-title" @cancel="merging && $event.preventDefault()">
    <div class="dialog-body">
      <div class="dialog-heading">
        <h2 id="merge-title">{{ grouping ? '编组' : '合并' }} {{ mergeSelection.length }} 个所选视频</h2>
        <button type="button" class="secondary" :disabled="merging" @click="mergeDialog.close()">关闭</button>
      </div>
      <form class="dialog-form" @submit.prevent="mergeVideos">
        <template v-if="grouping">
          <label for="collection-title">集合标题</label>
          <input id="collection-title" v-model="collectionTitle" maxlength="200" required />
          <p v-if="mergeSelection.length" class="muted">第一条勾选的视频 {{ decodeSelection(mergeSelection[0]).bvid }} 将作为主视频和封面来源。</p>
        </template>
        <template v-else>
          <label for="merge-uid">主视频所属 UP 主</label>
          <select id="merge-uid" v-model="targetUID" required>
            <option v-for="entry in creators" :key="entry.uid" :value="entry.uid">{{ entry.label || entry.name || `UID ${entry.uid}` }}</option>
          </select>
          <label for="merge-bvid">主视频 BV 号</label>
          <input id="merge-bvid" v-model="targetBVID" required />
        </template>
        <button class="primary" :disabled="merging || !(grouping ? collectionTitle : targetBVID).trim()">
          {{ merging ? '正在合并…' : grouping ? '确认编组' : '确认合并' }}
        </button>
      </form>
      <p v-if="mergeError" class="notice error" role="alert">{{ mergeError }}</p>
    </div>
  </dialog>

  <dialog ref="collectionDialog" aria-labelledby="collection-view-title" @close="collectionRequest?.abort()">
    <div class="dialog-body">
      <div class="dialog-heading">
        <h2 id="collection-view-title">{{ openedCollection?.title || '合集' }}</h2>
        <form method="dialog"><button class="secondary">关闭</button></form>
      </div>
      <p v-if="collectionError" class="notice error" role="alert">{{ collectionError }}</p>
      <ul v-else-if="openedCollection" class="collection-members">
        <li v-for="member in openedCollection.items" :key="selectionKey(member)">
          <label v-if="multiSelect && !member.isMain" class="muted"><input v-model="mergeSelection" type="checkbox" :value="selectionKey(member)" :aria-label="`选择 ${member.bvid} 以合并`" /> 选择</label>
          <a :href="listingURL(videoDetailURL(member), { uid, search: listedQuery, page: listing.page })">{{ member.bvid }}</a>
          <span v-if="member.isMain"> · 主视频</span>
          <button v-else-if="member.available" class="text-button" :disabled="changingMain" @click="makeMainVideo({ ...member, collectionId: openedCollection.id })">设为主视频</button>
        </li>
      </ul>
      <p v-else class="muted" role="status">正在加载合集…</p>
      <p v-if="mainChangeError" class="notice error" role="alert">{{ mainChangeError }}</p>
    </div>
  </dialog>

  <dialog ref="dialog" aria-labelledby="analysis-title" @close="closeAnalysis">
    <div v-if="selected" class="dialog-body">
      <div class="dialog-heading">
        <h2 id="analysis-title">识别游戏</h2>
        <form method="dialog"><button class="secondary" aria-label="关闭游戏识别窗口">关闭</button></form>
      </div>
      <p class="analysis-title">{{ selected.title }}</p>
      <p v-if="!aiConfigured" class="notice">请在后端配置 <code>AI_BASE_URL</code> 和 <code>AI_MODEL</code>，再重启服务。</p>
      <button class="primary" :disabled="!aiConfigured || analyzing" @click="analyze">{{ analyzing ? '正在识别…' : '开始识别' }}</button>
      <p v-if="analysisError" class="notice error" role="alert">{{ analysisError }}</p>
      <section v-if="result" class="analysis-result" aria-live="polite">
        <h3>识别结果 <small>{{ result.model }}</small></h3>
        <p>{{ result.game ?? '无法仅凭标题判断' }}</p>
      </section>
    </div>
  </dialog>
</template>
