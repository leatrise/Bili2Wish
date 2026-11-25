package main

import (
	"encoding/csv"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var baseVideoCSVColumns = []string{"uid", "bvid", "title", "description", "pic", "author", "length", "created"}
var linkVideoCSVColumns = slices.Concat(baseVideoCSVColumns, []string{"status", "merged_into_uid", "merged_into_bvid"})
var collectionVideoCSVColumns = slices.Concat(linkVideoCSVColumns, []string{"collection_id", "collection_title"})
var legacyGameCSVColumns = slices.Concat(collectionVideoCSVColumns, []string{
	"game_status", "game", "game_search_title", "game_model",
	"itad_query", "steam_term", "playstation_query", "nintendo_query",
})

var videoCSVColumns = slices.Concat(legacyGameCSVColumns, []string{"itad_slug", "steam_appid", "playstation_product_id", "nintendo_slug"})

func csvPageVideos(w http.ResponseWriter, r *http.Request) ([]videoKey, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "视频数据请求参数无效")
		return nil, false
	}
	values := query["video"]
	if values == nil {
		return nil, true
	}
	if len(values) > videoPageSize {
		writeError(w, http.StatusBadRequest, "本页视频数量超过上限")
		return nil, false
	}
	keys := make([]videoKey, 0, len(values))
	for _, value := range values {
		uid, bvid, ok := strings.Cut(value, ":")
		if !ok || uid == "" || bvid == "" {
			writeError(w, http.StatusBadRequest, "本页视频的 UID 或 BV 号无效")
			return nil, false
		}
		key := videoKey{uid, bvid}
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys, true
}

func (a app) exportVideos(w http.ResponseWriter, r *http.Request) {
	page, ok := csvPageVideos(w, r)
	if !ok {
		return
	}
	c := a.catalog
	c.mu.RLock()
	var creators []creator
	filename := "bili2wish-videos.csv"
	if page == nil {
		creators = make([]creator, 0, len(c.creators))
		for _, entry := range c.creators {
			creators = append(creators, *entry)
		}
	} else {
		filename = "bili2wish-videos-page.csv"
		for _, key := range page {
			item, found := c.findVideoLocked(key)
			if !found {
				c.mu.RUnlock()
				writeError(w, http.StatusConflict, "本页视频已变更，请刷新列表后重试")
				return
			}
			creators = append(creators, creator{UID: key.UID, videos: []video{item}})
		}
	}
	links, collections, titles := maps.Clone(c.links), maps.Clone(c.collections), maps.Clone(c.collectionTitles)
	matches, err := a.gameMatchesForExport()
	c.mu.RUnlock()
	if err != nil {
		log.Printf("read game matches for CSV: %v", err)
		writeError(w, http.StatusInternalServerError, "无法读取游戏识别结果")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write([]byte("\uFEFF")); err != nil {
		log.Printf("write video CSV: %v", err)
		return
	}
	writer := csv.NewWriter(w)
	if err := writer.Write(videoCSVColumns); err != nil {
		log.Printf("write video CSV: %v", err)
		return
	}
	for _, entry := range creators {
		for _, item := range entry.videos {
			status := ""
			key := videoKey{entry.UID, item.BVID}
			main := key
			target, merged := links[main]
			if merged {
				status = "merged"
				main = target
			}
			var collectionID, collectionTitle string
			if id := collections[main]; id != 0 {
				collectionID, collectionTitle = strconv.FormatInt(id, 10), csvText(titles[id])
			}
			var gameStatus, game, searchTitle, model string
			var keys platformSearchKeys
			var ids platformIDs
			if match, exists := matches[key]; exists && match.Title == item.Title {
				gameStatus, model = "unknown", csvText(match.Model)
				if match.Game != nil {
					gameStatus, game, searchTitle = "identified", csvText(*match.Game), csvText(match.SearchTitle)
					keys, ids = match.PlatformKeys, match.ProductIDs
				}
			}
			if err := writer.Write([]string{
				entry.UID, csvText(item.BVID), csvText(item.Title), csvText(item.Description),
				csvText(item.Cover), csvText(item.Author), csvText(item.Duration), strconv.FormatInt(item.PublishedAt, 10),
				status, target.UID, csvText(target.BVID),
				collectionID, collectionTitle,
				gameStatus, game, searchTitle, model,
				csvText(keys.ITAD), csvText(keys.Steam), csvText(keys.PlayStation), csvText(keys.Nintendo),
				ids.ITAD, ids.Steam, ids.PlayStation, ids.Nintendo,
			}); err != nil {
				log.Printf("write video CSV: %v", err)
				return
			}
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		log.Printf("write video CSV: %v", err)
	}
}

func csvText(value string) string {
	trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
	if strings.HasPrefix(value, "'") || (trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		// Spreadsheet apps can interpret untrusted text in CSV cells as formulas.
		return "'" + value
	}
	return value
}
