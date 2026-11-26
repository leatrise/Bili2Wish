export const videoDetailURL = (item) => `/videos/${encodeURIComponent(item.uid)}/${encodeURIComponent(item.bvid)}`

export const collectionURL = (item) => `/collections/${item.collectionId}`

export const libraryItemURL = (item) => item.collectionId ? collectionURL(item) : videoDetailURL(item)

export function listingURL(path, { uid, search, page }) {
  const params = new URLSearchParams()
  if (uid) params.set('uid', uid)
  if (search) params.set('search', search)
  if (page > 1) params.set('page', page)
  return params.size ? `${path}?${params}` : path
}

export function listingContext(fallbackUID) {
  const params = new URLSearchParams(window.location.search)
  return {
    uid: params.get('uid') || fallbackUID,
    search: params.get('search') || '',
    page: Number(params.get('page')) || 1,
  }
}

export const bilibiliVideoURL = (item) => `https://www.bilibili.com/video/${encodeURIComponent(item.bvid)}/`
