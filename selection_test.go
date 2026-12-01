package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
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
		dir:   t.TempDir(),
		byUID: map[string]*creator{"123": source, "456": main}, creators: []*creator{source, main},
	}
	q, err := openSyncQueue(c, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.db.Close() })
	if _, err := q.db.Exec(`
		INSERT INTO video_collections(id, main_uid, main_bvid, title, watched, interest)
		VALUES (9, '456', 'BVmain', 'Game series', 1, 'owned');
		INSERT INTO video_collection_members(uid, bvid, collection_id)
		VALUES ('123', 'BVmember1', 9), ('123', 'BVmember2', 9);
		INSERT INTO watched_videos(uid, bvid) VALUES ('123', 'BVother');
		INSERT INTO game_interests(game, interest) VALUES ('Game', 'like');
		INSERT INTO video_game_matches(uid, bvid, title, game, search_title, model)
		VALUES ('123', 'BVother', 'Episode standalone', 'Game', 'Game', '');
	`); err != nil {
		t.Fatal(err)
	}
	if err := c.loadLinks(q.db); err != nil {
		t.Fatal(err)
	}
	handler := (app{catalog: c, queue: q}).handler(c.dir)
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
			Items []videoListItem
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
		if !row.Watched || row.Interest != "owned" {
			t.Fatalf("incorrect collection marks: %+v", row)
		}
	}
	var keys []videoKey
	request("video-ids?q=Episode&keys=1", &keys)
	if !slices.Equal(keys, []videoKey{mainKey, {"123", "BVother"}}) {
		t.Fatalf("bulk selection does not match collapsed results: %+v", keys)
	}
	var browse struct {
		Items []videoListItem
		Count int
	}
	request("videos?grouped=1", &browse)
	if browse.Count != 2 || len(browse.Items) != 2 || browse.Items[0].CollectionSize != 3 || browse.Items[0].BVID != mainKey.BVID {
		t.Fatalf("default grouped browse did not show the collection: %+v", browse)
	}
	if row := browse.Items[1]; !row.Watched || row.Interest != "like" {
		t.Fatalf("incorrect standalone marks: %+v", row)
	}
	if _, err := q.db.Exec("UPDATE video_game_matches SET title='Old title' WHERE bvid='BVother'"); err != nil {
		t.Fatal(err)
	}
	request("videos?grouped=1", &browse)
	if row := browse.Items[1]; !row.Watched || row.Interest != "" {
		t.Fatalf("obsolete game match still supplies interest: %+v", row)
	}
}

func TestVideoNeighborsFollowGroupedSearchAcrossPages(t *testing.T) {
	source := &creator{UID: "123", videos: []video{{BVID: "BVhidden", Title: "Unrelated"}}}
	for i := 1; i < videoPageSize; i++ {
		source.videos = append(source.videos, video{BVID: fmt.Sprintf("BVmatch%02d", i), Title: "Episode"})
	}
	source.videos = append(source.videos,
		video{BVID: "BVmember1", Title: "Episode one"},
		video{BVID: "BVmember2", Title: "Episode two"},
		video{BVID: "BVlast", Title: "Episode standalone"},
	)
	main := &creator{UID: "456", videos: []video{{BVID: "BVmain", Title: "Main footage"}}}
	mainKey := videoKey{"456", "BVmain"}
	c := &catalog{
		byUID: map[string]*creator{"123": source, "456": main}, creators: []*creator{source, main},
		links:       map[videoKey]videoKey{{"123", "BVmember1"}: mainKey, {"123", "BVmember2"}: mainKey},
		collections: map[videoKey]int64{mainKey: 9},
	}
	handler := (app{catalog: c}).handler(t.TempDir())
	type neighbor struct {
		UID          string
		BVID         string
		CollectionID int64
		Page         int
	}
	for _, tc := range []struct {
		params         string
		page           int
		previous, next *neighbor
	}{
		{"bvid=BVhidden", 1, nil, &neighbor{UID: "123", BVID: "BVmatch01", Page: 1}},
		{"bvid=BVhidden&q=episode", 0, nil, nil},
		{"collectionId=9&q=episode", 1, &neighbor{UID: "123", BVID: "BVmatch17", Page: 1}, &neighbor{UID: "123", BVID: "BVlast", Page: 2}},
		{"bvid=BVlast&q=episode", 2, &neighbor{UID: "456", BVID: "BVmain", CollectionID: 9, Page: 1}, nil},
		{"bvid=BVlast", 2, &neighbor{UID: "456", BVID: "BVmain", CollectionID: 9, Page: 2}, nil},
	} {
		t.Run(tc.params, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/creators/123/video-neighbors?"+tc.params, nil))
			var result struct {
				Previous, Next *neighbor
				Page           int
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); w.Code != http.StatusOK || err != nil {
				t.Fatalf("unexpected response: %d %s (%v)", w.Code, w.Body.String(), err)
			}
			if result.Page != tc.page || !reflect.DeepEqual(result.Previous, tc.previous) || !reflect.DeepEqual(result.Next, tc.next) {
				t.Fatalf("incorrect navigation: %s", w.Body.String())
			}
		})
	}
}
