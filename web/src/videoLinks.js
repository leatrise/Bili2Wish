export const videoDetailURL = (item) => `/videos/${encodeURIComponent(item.uid)}/${encodeURIComponent(item.bvid)}`

export const bilibiliVideoURL = (item) => `https://www.bilibili.com/video/${encodeURIComponent(item.bvid)}/`
