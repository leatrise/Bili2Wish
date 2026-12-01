package main

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestImportCSVCollectionModes(t *testing.T) {
	c, err := openCatalog(t.TempDir(), "123,456")
	if err != nil {
		t.Fatal(err)
	}
	q, err := openSyncQueue(c, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	defer q.db.Close()
	handler := (app{catalog: c, queue: q}).handler(t.TempDir())
	row := func(uid, bvid, status, target, id, title string) []string {
		targetUID := ""
		if target != "" {
			targetUID = "123"
		}
		return []string{uid, bvid, bvid, "", "", "", "", "0", status, targetUID, target, id, title}
	}
	post := func(query string, header []string, rows ...[]string) *httptest.ResponseRecorder {
		t.Helper()
		var body strings.Builder
		if err := csv.NewWriter(&body).WriteAll(append([][]string{header}, rows...)); err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/videos/import"+query, strings.NewReader(body.String())))
		return response
	}
	postOK := func(query string, header []string, rows ...[]string) {
		t.Helper()
		if response := post(query, header, rows...); response.Code != http.StatusOK {
			t.Fatalf("import %s: %d %s", query, response.Code, response.Body.String())
		}
	}

	oldMain := videoKey{"123", "BVold"}
	newMain := videoKey{"123", "BVnew"}
	member := videoKey{"123", "BVmember"}
	addition := videoKey{"123", "BVadded"}
	other := videoKey{"456", "BVother"}
	postOK("?mode=compatible", collectionVideoCSVColumns,
		row("123", "BVold", "", "", "10", "Existing"),
		row("123", "BVmember", "merged", "BVold", "10", "Existing"),
		row("456", "BVother", "merged", "BVold", "10", "Existing"))
	const compatible = "?uid=123&mode=compatible"
	const overwrite = "?uid=123&mode=overwrite"
	changed := [][]string{
		row("123", "BVold", "", "", "10", "Renamed"),
		row("123", "BVnew", "", "", "20", "New group"),
		row("123", "BVmember", "merged", "BVnew", "20", "New group"),
		row("123", "BVadded", "merged", "BVnew", "20", "New group"),
	}
	postOK(compatible, collectionVideoCSVColumns, changed...)
	if c.links[member] != oldMain || c.links[addition] != newMain || c.collectionTitles[10] != "Existing" {
		t.Fatalf("compatible mode changed existing grouping or failed to add a new member: %v %v", c.links, c.collectionTitles)
	}
	postOK(overwrite, collectionVideoCSVColumns, changed...)
	if c.links[member] != newMain || c.links[other] != oldMain || c.collectionTitles[10] != "Renamed" {
		t.Fatalf("overwrite did not apply grouping within the imported rows: %v %v", c.links, c.collectionTitles)
	}
	moveMain := row("123", "BVold", "merged", "BVnew", "20", "New group")
	if response := post(overwrite, collectionVideoCSVColumns, moveMain); response.Code != http.StatusBadRequest || c.links[other] != oldMain {
		t.Fatalf("overwrite should protect unlisted members: %d %s", response.Code, response.Body.String())
	}
	standalone := row("123", "BVmember", "", "", "", "")
	postOK(overwrite, baseVideoCSVColumns, standalone[:len(baseVideoCSVColumns)])
	if c.links[member] != newMain {
		t.Fatal("old CSV without grouping columns cleared the video's membership")
	}
	postOK(overwrite, collectionVideoCSVColumns, standalone)
	if c.links[member] != (videoKey{}) || c.links[addition] != newMain {
		t.Fatalf("overwrite did not unlink just the explicitly ungrouped video: %v", c.links)
	}
}

func TestImportCreatorVideosCSV(t *testing.T) {
	c, err := openCatalog(t.TempDir(), "123,456")
	if err != nil {
		t.Fatal(err)
	}
	main := videoKey{"456", "BVshared"}
	member := videoKey{"123", "BVshared"}
	c.byUID["123"].videos = []video{{BVID: member.BVID, Title: "Member"}, {BVID: "BVother", Title: "Other"}}
	c.byUID["456"].videos = []video{{BVID: main.BVID, Title: "Main"}}
	q, err := openSyncQueue(c, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	defer q.db.Close()
	c.byUID[member.UID].Status = "paused"
	c.links[member], c.collections[main], c.collectionTitles[1] = main, 1, "Collection"
	a := app{catalog: c, queue: q}
	handler := a.handler(t.TempDir())
	const scope = "?uid=456"
	exported := httptest.NewRecorder()
	handler.ServeHTTP(exported, httptest.NewRequest(http.MethodGet, "/api/videos/export?uid="+main.UID, nil))
	data := strings.TrimPrefix(exported.Body.String(), "\uFEFF")
	rows, err := csv.NewReader(strings.NewReader(data)).ReadAll()
	if exported.Code != http.StatusOK || err != nil || len(rows) != 2 || rows[1][0] != main.UID || rows[1][1] != main.BVID || rows[1][12] != "Collection" {
		t.Fatalf("unexpected creator export: %d %v %v", exported.Code, rows, err)
	}

	rows[1][2], rows[1][12], rows[1][13], rows[1][14] = "Updated", "Renamed", "identified", "Game"
	added := append([]string(nil), rows[1]...)
	added[1], added[2], added[11], added[12] = "BVnew", "New", "", ""
	outside := append([]string(nil), rows[1]...)
	outside[0] = member.UID
	unknown := append([]string(nil), rows[1]...)
	unknown[0] = "789"
	var edited strings.Builder
	if err := csv.NewWriter(&edited).WriteAll(append(rows, added, outside, unknown)); err != nil {
		t.Fatal(err)
	}
	imported := httptest.NewRecorder()
	handler.ServeHTTP(imported, httptest.NewRequest(http.MethodPost, "/api/videos/import"+scope, strings.NewReader(edited.String())))
	if imported.Code != http.StatusOK || imported.Body.String() != "{\"imported\":2}\n" {
		t.Fatalf("unexpected creator import: %d %s", imported.Code, imported.Body.String())
	}
	match, err := a.videoGameMatch(main, "Updated")
	updated, _ := c.findVideoLocked(main)
	newVideo, _ := c.findVideoLocked(videoKey{main.UID, "BVnew"})
	if err != nil || match == nil || match.Game == nil || *match.Game != "Game" || updated.Title != "Updated" || newVideo.Title != "New" {
		t.Fatalf("creator videos or game match were not imported: %+v (%v)", match, err)
	}
	if c.byUID[member.UID].videos[0].Title != "Member" || c.links[member] != main || c.collectionTitles[1] != "Collection" {
		t.Fatal("creator import changed another creator's video or its collection")
	}

	for query, want := range map[string]int{"?uid=789": http.StatusNotFound, "?uid=": http.StatusBadRequest, "?video=456%3ABVshared": http.StatusBadRequest, "?uid=123": http.StatusConflict} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/videos/import"+query, strings.NewReader(edited.String())))
		if w.Code != want {
			t.Errorf("import %s: got %d, want %d", query, w.Code, want)
		}
	}
}

func TestImportVideosCSV(t *testing.T) {
	dir := t.TempDir()
	c, err := openCatalog(dir, "123")
	if err != nil {
		t.Fatal(err)
	}
	retained := video{BVID: "BVold", PublishedAt: 1}
	c.byUID["123"].videos = []video{retained, {BVID: "BVupdate", Title: "Old"}}
	updated := video{BVID: "BVupdate", Title: "'=literal", Description: "=literal\n第二行", PublishedAt: 2}
	addition := video{BVID: "BVnew", Title: "New", PublishedAt: 3}
	sourceCatalog, err := openCatalog(t.TempDir(), "123,456")
	if err != nil {
		t.Fatal(err)
	}
	sourceCatalog.byUID["123"].videos = []video{updated, addition}
	sourceCatalog.byUID["456"].videos = []video{updated}
	sourceQueue, err := openSyncQueue(sourceCatalog, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	defer sourceQueue.db.Close()
	source := app{catalog: sourceCatalog, queue: sourceQueue}
	name := "已识别游戏"
	keys := platformSearchKeys{ITAD: "ITAD title", Steam: "Steam & DLC", PlayStation: "PS5 繁體名", Nintendo: "Nintendo: Title"}
	known := &gameMatch{Game: &name, SearchTitle: "original title", Model: "test-model", PlatformKeys: keys, ProductIDs: platformIDs{ITAD: "grand-theft-auto-vi-xbox-series-xs", Steam: "305620", PlayStation: "EP1004-PPSA01547_00-GTAVISTANDARD001", Nintendo: "test-switch"}}
	if err := source.saveVideoGameMatch(videoKey{"123", updated.BVID}, updated.Title, known); err != nil {
		t.Fatal(err)
	}
	if err := source.saveVideoGameMatch(videoKey{"456", updated.BVID}, updated.Title, &gameMatch{Model: "test-model"}); err != nil {
		t.Fatal(err)
	}
	exported := httptest.NewRecorder()
	source.exportVideos(exported, httptest.NewRequest(http.MethodGet, "/api/videos/export", nil))
	targetQueue, err := openSyncQueue(c, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	defer targetQueue.db.Close()
	handler := (app{catalog: c, queue: targetQueue}).handler(dir)
	for i := 0; i < 2; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/videos/import", strings.NewReader(exported.Body.String())))
		if response.Code != http.StatusOK || response.Body.String() != "{\"imported\":3}\n" {
			t.Fatalf("unexpected import response: %d %s", response.Code, response.Body.String())
		}
	}
	reopened, err := openCatalog(dir, "123")
	if err != nil {
		t.Fatal(err)
	}
	if items, _ := reopened.videos("123"); !reflect.DeepEqual(items, []video{addition, updated, retained}) {
		t.Fatalf("unexpected persisted videos for creator 123: %+v", items)
	}
	reopenedQueue, err := openSyncQueue(reopened, bilibiliClient{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopenedQueue.db.Close()
	if items, _ := reopened.videos("456"); !reflect.DeepEqual(items, []video{updated}) {
		t.Fatalf("unexpected persisted videos for imported creator 456: %+v", items)
	}
	destination := app{catalog: reopened, queue: reopenedQueue}
	if actual, err := destination.videoGameMatch(videoKey{"123", updated.BVID}, updated.Title); err != nil || !reflect.DeepEqual(actual, known) {
		t.Fatalf("saved platform parameters were not restored verbatim: %+v (%v)", actual, err)
	}
	if actual, err := destination.videoGameMatch(videoKey{"456", updated.BVID}, updated.Title); err != nil || actual == nil || actual.Game != nil {
		t.Fatalf("inconclusive match was not restored independently: %+v (%v)", actual, err)
	}
	if actual, err := destination.videoGameMatch(videoKey{"123", addition.BVID}, addition.Title); err != nil || actual != nil {
		t.Fatalf("unanalyzed video gained a result: %+v (%v)", actual, err)
	}

	c.byUID["456"].Status = "paused"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/videos/import", strings.NewReader(exported.Body.String())))
	if response.Code != http.StatusConflict {
		t.Fatalf("expected a conflict for a paused sync, got %d", response.Code)
	}
}
