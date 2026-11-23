package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestListVideoIDsIncludesAllSearchPages(t *testing.T) {
	entry := &creator{videos: []video{{BVID: "BVother", Title: "unrelated"}}}
	want := make([]string, 25)
	for i := range want {
		want[i] = fmt.Sprintf("BVmatch%02d", i)
		entry.videos = append(entry.videos, video{BVID: want[i], Title: "Game update"})
	}
	a := app{catalog: &catalog{byUID: map[string]*creator{"123": entry}}}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/creators/123/video-ids?q=GAME&page=2", nil)
	a.handler(t.TempDir()).ServeHTTP(w, r)
	var ids []string
	if err := json.Unmarshal(w.Body.Bytes(), &ids); w.Code != 200 || err != nil || !slices.Equal(ids, want) {
		t.Fatalf("expected all matching IDs in catalog order: %d %s (%v)", w.Code, w.Body.String(), err)
	}
}
