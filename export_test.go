package main

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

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
		{"uid", "bvid", "title", "description", "pic", "author", "length", "created", "status", "merged_into_uid", "merged_into_bvid", "collection_id", "collection_title", "game_status", "game", "game_search_title", "game_model", "itad_query", "steam_term", "playstation_query", "nintendo_query", "itad_slug", "steam_appid", "playstation_product_id", "nintendo_slug"},
		append([]string{"123", "BVfirst", "视频一", description, "https://example.test/cover", "作者", "10:20", "1760000000", "", "", "", "", ""}, make([]string, 12)...),
		append([]string{"456", "BVsecond", "'=1+1", "", "", "", "", "0", "", "", "", "", ""}, make([]string, 12)...),
	}
	if !hadBOM || err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("unexpected CSV rows: BOM %v, rows %v, error %v", hadBOM, rows, err)
	}
}
