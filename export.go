package main

import (
	"encoding/csv"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var baseVideoCSVColumns = []string{"uid", "bvid", "title", "description", "pic", "author", "length", "created"}
var linkVideoCSVColumns = slices.Concat(baseVideoCSVColumns, []string{"status", "merged_into_uid", "merged_into_bvid"})
var videoCSVColumns = slices.Concat(linkVideoCSVColumns, []string{"collection_id", "collection_title"})

func (a app) exportVideos(w http.ResponseWriter, _ *http.Request) {
	c := a.catalog
	c.mu.RLock()
	creators := make([]creator, 0, len(c.creators))
	for _, entry := range c.creators {
		creators = append(creators, *entry)
	}
	links, collections, titles := maps.Clone(c.links), maps.Clone(c.collections), maps.Clone(c.collectionTitles)
	c.mu.RUnlock()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="bili2wish-videos.csv"`)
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
			main := videoKey{entry.UID, item.BVID}
			target, merged := links[main]
			if merged {
				status = "merged"
				main = target
			}
			var collectionID, collectionTitle string
			if id := collections[main]; id != 0 {
				collectionID, collectionTitle = strconv.FormatInt(id, 10), csvText(titles[id])
			}
			if err := writer.Write([]string{
				entry.UID, csvText(item.BVID), csvText(item.Title), csvText(item.Description),
				csvText(item.Cover), csvText(item.Author), csvText(item.Duration), strconv.FormatInt(item.PublishedAt, 10),
				status, target.UID, csvText(target.BVID),
				collectionID, collectionTitle,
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
