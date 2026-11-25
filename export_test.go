package main

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestExportCreatorVideosCSV(t *testing.T) {
	c, err := openCatalog(t.TempDir(), "123,456")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= videoPageSize; i++ {
		c.byUID["123"].videos = append(c.byUID["123"].videos, video{BVID: "BV" + strconv.Itoa(i), Title: "Selected creator"})
	}
	c.byUID["456"].videos = []video{{BVID: "BVmain", Title: "Other creator"}}
	q, err := openSyncQueue(c, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	defer q.db.Close()
	main := videoKey{"456", "BVmain"}
	c.links[videoKey{"123", "BV0"}], c.collections[main] = main, 1
	handler := (app{catalog: c, queue: q}).handler(t.TempDir())
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/videos/export?uid=123&page=2&q=unmatched", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Disposition") != `attachment; filename="bili2wish-videos-123.csv"` {
		t.Fatalf("unexpected creator download: %d %v", w.Code, w.Header())
	}
	data := strings.TrimPrefix(w.Body.String(), "\uFEFF")
	rows, err := csv.NewReader(strings.NewReader(data)).ReadAll()
	if err != nil || len(rows) != videoPageSize+2 {
		t.Fatalf("unexpected creator rows: %d (%v)", len(rows), err)
	}
	for i, row := range rows[1:] {
		if row[0] != "123" || row[1] != "BV"+strconv.Itoa(i) {
			t.Fatalf("unexpected video at row %d: %v", i+1, row)
		}
	}
	if rows[1][8] != "merged" || rows[1][9] != main.UID || rows[1][10] != main.BVID {
		t.Fatalf("missing cross-creator collection link: %v", rows[1])
	}

	for query, want := range map[string]int{"?uid=789": http.StatusNotFound, "?uid=": http.StatusBadRequest, "?video=123%3ABV0": http.StatusBadRequest} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/videos/export"+query, nil))
		if w.Code != want {
			t.Errorf("export %s: got %d, want %d", query, w.Code, want)
		}
	}
}

func TestExportVideosCSV(t *testing.T) {
	description := "第一行，包含逗号,和\"引号\"\n第二行"
	a := app{catalog: &catalog{dir: t.TempDir(), creators: []*creator{
		{UID: "123", videos: []video{{BVID: "BVfirst", Title: "视频一", Description: description, Cover: "https://example.test/cover", Author: "作者", Duration: "10:20", PublishedAt: 1760000000}}},
		{UID: "456", videos: []video{{BVID: "BVsecond", Title: "=1+1"}}},
	}}}
	q, err := openSyncQueue(a.catalog, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	defer q.db.Close()
	a.queue = q
	w := httptest.NewRecorder()
	a.handler(t.TempDir()).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/videos/export", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
		w.Header().Get("Content-Disposition") != `attachment; filename="bili2wish-videos.csv"` {
		t.Fatalf("unexpected download response: %d %v", w.Code, w.Header())
	}
	data, hadBOM := strings.CutPrefix(w.Body.String(), "\uFEFF")
	rows, err := csv.NewReader(strings.NewReader(data)).ReadAll()
	want := [][]string{
		{"uid", "bvid", "title", "description", "pic", "author", "length", "created", "status", "merged_into_uid", "merged_into_bvid", "collection_id", "collection_title", "game_status", "game", "game_search_title", "game_model", "itad_query", "steam_term", "playstation_query", "nintendo_query", "itad_slug", "steam_appid", "playstation_product_id", "nintendo_slug", "collection_watched", "collection_interest", "note", "collection_note"},
		append([]string{"123", "BVfirst", "视频一", description, "https://example.test/cover", "作者", "10:20", "1760000000", "", "", "", "", ""}, make([]string, 16)...),
		append([]string{"456", "BVsecond", "'=1+1", "", "", "", "", "0", "", "", "", "", ""}, make([]string, 16)...),
	}
	if !hadBOM || err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("unexpected CSV rows: BOM %v, rows %v, error %v", hadBOM, rows, err)
	}
}
