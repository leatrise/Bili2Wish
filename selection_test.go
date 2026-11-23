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

func TestSearchShowsCollectionOnceWithMainVideo(t *testing.T) {
	source := &creator{UID: "123", videos: []video{
		{BVID: "BVmember1", Title: "Episode one"}, {BVID: "BVmember2", Title: "Episode two"},
		{BVID: "BVother", Title: "Episode standalone"},
	}}
	main := &creator{UID: "456", videos: []video{{BVID: "BVmain", Title: "Main footage", Cover: "main-cover"}}}
	mainKey := videoKey{"456", "BVmain"}
	c := &catalog{
		byUID: map[string]*creator{"123": source, "456": main}, creators: []*creator{source, main},
		links:       map[videoKey]videoKey{{"123", "BVmember1"}: mainKey, {"123", "BVmember2"}: mainKey},
		collections: map[videoKey]int64{mainKey: 9}, collectionTitles: map[int64]string{9: "Game series"},
	}
	handler := (app{catalog: c}).handler(t.TempDir())
	request := func(path string, output any) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/creators/123/"+path, nil))
		if err := json.Unmarshal(w.Body.Bytes(), output); w.Code != 200 || err != nil {
			t.Fatalf("unexpected response: %d %s (%v)", w.Code, w.Body.String(), err)
		}
	}
	for _, tc := range []struct {
		query string
		count int
	}{{"Episode", 2}, {"Game+series", 1}, {"Main+footage", 1}} {
		var results struct {
			Items []videoRow
			Count int
		}
		request("videos?q="+tc.query, &results)
		if results.Count != tc.count || len(results.Items) != tc.count {
			t.Fatalf("search did not collapse the collection for %q: %+v", tc.query, results)
		}
		row := results.Items[0]
		if row.BVID != mainKey.BVID || row.UID != mainKey.UID || row.Cover != "main-cover" || row.CollectionSize != 3 || row.CollectionTitle != "Game series" {
			t.Fatalf("incorrect collection representative: %+v", row)
		}
	}
	var keys []videoKey
	request("video-ids?q=Episode&keys=1", &keys)
	if !slices.Equal(keys, []videoKey{mainKey, {"123", "BVother"}}) {
		t.Fatalf("bulk selection does not match collapsed results: %+v", keys)
	}
	var browse struct {
		Items []videoRow
		Count int
	}
	request("videos?grouped=1", &browse)
	if browse.Count != 2 || len(browse.Items) != 2 || browse.Items[0].CollectionSize != 3 || browse.Items[0].BVID != mainKey.BVID {
		t.Fatalf("default grouped browse did not show the collection: %+v", browse)
	}
}
