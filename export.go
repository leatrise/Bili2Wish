package main

import (
	"encoding/csv"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var baseVideoCSVColumns = []string{"uid", "bvid", "title", "description", "pic", "author", "length", "created"}
var videoCSVColumns = slices.Concat(baseVideoCSVColumns, []string{"status", "merged_into_uid", "merged_into_bvid"})

func (a app) exportVideos(w http.ResponseWriter, _ *http.Request) {
	creators := a.catalog.status()
	links := a.catalog.videoLinks()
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
			target, merged := links[videoKey{entry.UID, item.BVID}]
			if merged {
				status = "merged"
			}
			if err := writer.Write([]string{
				entry.UID, csvText(item.BVID), csvText(item.Title), csvText(item.Description),
				csvText(item.Cover), csvText(item.Author), csvText(item.Duration), strconv.FormatInt(item.PublishedAt, 10),
				status, target.UID, csvText(target.BVID),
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
