package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestImportVideosCSV(t *testing.T) {
	dir := t.TempDir()
	c, err := openCatalog(dir, "123,456")
	if err != nil {
		t.Fatal(err)
	}
	retained := video{BVID: "BVold", PublishedAt: 1}
	c.byUID["123"].videos = []video{retained, {BVID: "BVupdate", Title: "Old"}}
	updated := video{BVID: "BVupdate", Title: "'=literal", Description: "=literal\n第二行", PublishedAt: 2}
	addition := video{BVID: "BVnew", Title: "New", PublishedAt: 3}
	source := app{catalog: &catalog{creators: []*creator{
		{UID: "123", videos: []video{updated, addition}},
		{UID: "456", videos: []video{updated}},
	}}}
	exported := httptest.NewRecorder()
	source.exportVideos(exported, nil)
	handler := (app{catalog: c}).handler(dir)
	for i := 0; i < 2; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/videos/import", strings.NewReader(exported.Body.String())))
		if response.Code != http.StatusOK || response.Body.String() != "{\"imported\":3}\n" {
			t.Fatalf("unexpected import response: %d %s", response.Code, response.Body.String())
		}
	}
	reopened, err := openCatalog(dir, "123,456")
	if err != nil {
		t.Fatal(err)
	}
	if items, _ := reopened.videos("123"); !reflect.DeepEqual(items, []video{addition, updated, retained}) {
		t.Fatalf("unexpected persisted videos for creator 123: %+v", items)
	}
	if items, _ := reopened.videos("456"); !reflect.DeepEqual(items, []video{updated}) {
		t.Fatalf("unexpected persisted videos for creator 456: %+v", items)
	}

	c.byUID["456"].Status = "paused"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/videos/import", strings.NewReader(exported.Body.String())))
	if response.Code != http.StatusConflict {
		t.Fatalf("expected a conflict for a paused sync, got %d", response.Code)
	}
}
