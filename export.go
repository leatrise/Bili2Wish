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

var productVideoCSVColumns = slices.Concat(legacyGameCSVColumns, []string{"itad_slug", "steam_appid", "playstation_product_id", "nintendo_slug"})

var markedVideoCSVColumns = slices.Concat(productVideoCSVColumns, []string{"collection_watched", "collection_interest"})

var notedVideoCSVColumns = slices.Concat(markedVideoCSVColumns, []string{"note"})
var videoCSVColumns = slices.Concat(notedVideoCSVColumns, []string{"collection_note"})

type collectionCSVMetadata struct {
	collectionMarks
	note string
}

func (a app) collectionMetadataForExport() (map[int64]collectionCSVMetadata, error) {
	rows, err := a.queue.db.Query("SELECT id,watched,interest,note FROM video_collections")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	metadata := map[int64]collectionCSVMetadata{}
	for rows.Next() {
		var id int64
		var entry collectionCSVMetadata
		if err := rows.Scan(&id, &entry.Watched, &entry.Interest, &entry.note); err != nil {
			return nil, err
		}
		metadata[id] = entry
	}
	return metadata, rows.Err()
}

func csvCreatorUID(w http.ResponseWriter, r *http.Request) (string, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	uid := query.Get("uid")
	if err != nil || query.Has("video") || (query.Has("uid") && (len(query["uid"]) != 1 || !validCreatorUID(uid))) {
		writeError(w, http.StatusBadRequest, "视频 CSV 请求参数无效")
		return "", false
	}
	return uid, true
}

func (a app) exportVideos(w http.ResponseWriter, r *http.Request) {
	uid, ok := csvCreatorUID(w, r)
	if !ok {
		return
	}
	c := a.catalog
	c.mu.RLock()
	var creators []creator
	filename := "bili2wish-videos.csv"
	if uid == "" {
		creators = make([]creator, 0, len(c.creators))
		for _, entry := range c.creators {
			creators = append(creators, *entry)
		}
	} else {
		entry := c.byUID[uid]
		if entry == nil {
			c.mu.RUnlock()
			writeError(w, http.StatusNotFound, "UP 主未配置")
			return
		}
		creators = []creator{*entry}
		filename = "bili2wish-videos-" + uid + ".csv"
	}
	links, collections, titles := maps.Clone(c.links), maps.Clone(c.collections), maps.Clone(c.collectionTitles)
	metadata, err := a.collectionMetadataForExport()
	if err != nil {
		c.mu.RUnlock()
		writeError(w, 500, "无法读取合集数据")
		return
	}
	notes, err := a.videoNotesForExport(uid)
	if err != nil {
		c.mu.RUnlock()
		writeError(w, 500, "无法读取视频备注")
		return
	}
	matches, err := a.gameMatchesForExport(uid)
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
			var collectionID, collectionTitle, watched, interest, collectionNote string
			if id := collections[main]; id != 0 {
				entry := metadata[id]
				watched, interest, collectionNote = strconv.FormatBool(entry.Watched), entry.Interest, csvText(entry.note)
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
				ids.ITAD, ids.Steam, ids.PlayStation, ids.Nintendo, watched, interest, csvText(notes[key]), collectionNote,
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
