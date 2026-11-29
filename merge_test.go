package main

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMergeVideosAndRoundTripCSV(t *testing.T) {
	open := func(dir string) app {
		t.Helper()
		c, err := openCatalog(dir, "123,456")
		if err != nil {
			t.Fatal(err)
		}
		q, err := openSyncQueue(c, bilibiliClient{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = q.db.Close() })
		return app{catalog: c, queue: q}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>Bili2Wish</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	a := open(dir)
	a.catalog.byUID["123"].videos = []video{{BVID: "BVone", Title: "第一条", Description: "视频简介", Cover: "https://example.test/first"}, {BVID: "BVtwo"}, {BVID: "BVthree"}}
	a.catalog.byUID["456"].videos = []video{{BVID: "BVmain", Cover: "https://example.test/main-cover"}}
	a.catalog.byUID["123"].videos[0].PublishedAt = 20
	a.catalog.byUID["123"].videos[1].PublishedAt = 10
	a.catalog.byUID["456"].videos[0].PublishedAt = 30
	for _, entry := range a.catalog.creators {
		if err := a.catalog.save(entry.UID, snapshot{SyncedAt: time.Now(), Videos: entry.videos}); err != nil {
			t.Fatal(err)
		}
	}
	request := func(a app, method, path, body string, want int) string {
		t.Helper()
		response := httptest.NewRecorder()
		a.handler(dir).ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
		if response.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, response.Code, want, response.Body.String())
		}
		return response.Body.String()
	}
	request(a, "POST", "/api/videos/merge", `{"sources":[{"uid":"123","bvid":"BVone"},{"uid":"123","bvid":"BVtwo"}],"target":{"uid":"123","bvid":"BVthree"},"title":"首个集合"}`, 200)
	id := a.catalog.collections[videoKey{"123", "BVthree"}]
	request(a, "POST", "/api/videos/merge", `{"sources":[{"uid":"123","bvid":"BVthree"}],"target":{"uid":"456","bvid":"BVmain"}}`, 200)
	if id == 0 || a.catalog.collections[videoKey{"456", "BVmain"}] != id {
		t.Fatal("moving a group to an ungrouped main changed its ID")
	}
	request(a, "POST", "/api/videos/merge", `{"sources":[{"uid":"456","bvid":"BVmain"}],"target":{"uid":"123","bvid":"BVone"}}`, 400)
	checkLinks := func(a app) {
		t.Helper()
		links := a.catalog.videoLinks()
		for _, bv := range []string{"BVone", "BVtwo", "BVthree"} {
			if links[videoKey{"123", bv}] != (videoKey{"456", "BVmain"}) {
				t.Fatalf("expected all videos to point to BVmain: %+v", links)
			}
		}
	}
	checkLinks(a)
	collectionURL := "/api/video-collections/" + strconv.FormatInt(id, 10)
	request(a, "PUT", "/api/video-collections/0/title", `{"title":"新名称"}`, 400)
	request(a, "PUT", "/api/video-collections/999/title", `{"title":"新名称"}`, 404)
	request(a, "PUT", collectionURL+"/title", `{"title":"   "}`, 400)
	request(a, "PUT", collectionURL+"/title", `{"title":"`+strings.Repeat("字", 201)+`"}`, 400)
	request(a, "PUT", collectionURL+"/title", `{"title":"  修改后的合集  "}`, 200)
	checkLinks(a)
	var listing struct{ Items []videoRow }
	body := request(a, "GET", "/api/creators/123/videos", "", 200)
	if err := json.Unmarshal([]byte(body), &listing); err != nil || len(listing.Items) != 3 ||
		listing.Items[0].BVID != "BVone" || listing.Items[0].Status != "merged" || listing.Items[0].MergedInto == nil ||
		listing.Items[0].CollectionID != id || listing.Items[0].CollectionTitle != "修改后的合集" {
		t.Fatalf("merged state is missing from listing: %s", body)
	}
	body = request(a, "PUT", "/api/videos/interest", `{"videos":[{"uid":"123","bvid":"BVtwo"}],"interest":"normal"}`, 200)
	if !strings.Contains(body, `"watched":true`) {
		t.Fatalf("interest update did not return the new viewing status: %s", body)
	}
	assertMarks := func(a app) {
		t.Helper()
		for _, path := range []string{collectionURL, "/api/creators/123/videos/BVone", "/api/creators/456/videos/BVmain"} {
			var marks collectionMarks
			body := request(a, "GET", path, "", 200)
			if err := json.Unmarshal([]byte(body), &marks); err != nil || !marks.Watched || marks.Interest != "normal" {
				t.Fatalf("missing shared marks on %s: %s", path, body)
			}
		}
	}
	assertMarks(a)
	const memberURL = "/api/creators/123/videos/BVtwo"
	const noteBody = `{"note":"=第一行,\n第二行"}`
	request(a, "PUT", memberURL+"/note", noteBody, 200)
	checkNote := func(a app, path, want string) {
		t.Helper()
		var detail struct{ Note *string }
		body := request(a, "GET", path, "", 200)
		if err := json.Unmarshal([]byte(body), &detail); err != nil || detail.Note == nil || *detail.Note != want {
			t.Fatalf("unexpected note at %s: %s", path, body)
		}
	}
	checkNote(a, "/api/creators/456/videos/BVmain", "")
	request(a, "PUT", collectionURL+"/note", `{"note":"合集第一行\n合集第二行"}`, 200)
	checkNote(a, collectionURL, "合集第一行\n合集第二行")
	checkNote(a, memberURL, "=第一行,\n第二行")
	data := request(a, "GET", "/api/videos/export", "", 200)
	if err := a.queue.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := open(dir)
	checkLinks(reopened)
	if page := request(reopened, "GET", "/collections/"+strconv.FormatInt(id, 10), "", 200); !strings.Contains(page, "Bili2Wish") {
		t.Fatalf("collection permalink did not serve the frontend: %s", page)
	}
	if page := request(reopened, "GET", "/videos/123/BVone", "", 200); !strings.Contains(page, "Bili2Wish") {
		t.Fatalf("video permalink did not serve the frontend: %s", page)
	}
	var detail videoRow
	body = request(reopened, "GET", "/api/creators/123/videos/BVone", "", 200)
	if err := json.Unmarshal([]byte(body), &detail); err != nil || detail.Title != "第一条" || detail.Description != "视频简介" ||
		detail.UID != "123" || detail.CollectionID != id || detail.MergedInto == nil || detail.CollectionTitle != "修改后的合集" {
		t.Fatalf("video detail lost metadata or collection information: %s", body)
	}
	request(reopened, "GET", "/api/creators/456/videos/BVone", "", 404)
	request(reopened, "POST", "/api/videos/merge", `{"sources":[{"uid":"123","bvid":"BVtwo"}],"target":{"uid":"123","bvid":"BVone"},"title":"第一条为主"}`, 200)
	var collection videoCollection
	body = request(reopened, "GET", collectionURL, "", 200)
	if err := json.Unmarshal([]byte(body), &collection); err != nil || collection.ID != id ||
		collection.Main != (videoKey{"123", "BVone"}) || len(collection.Members) != 3 ||
		collection.Title != "第一条为主" || collection.Cover != "https://example.test/first" {
		t.Fatalf("unexpected collection after switching main: %s", body)
	}
	if len(collection.Items) != 4 {
		t.Fatalf("unexpected collection size: %d", len(collection.Items))
	}
	for i, bv := range []string{"BVtwo", "BVone", "BVmain", "BVthree"} {
		item := collection.Items[i]
		if item.BVID != bv || item.IsMain != (bv == "BVone") || !item.Available {
			t.Fatalf("unexpected chronological collection item: %+v", item)
		}
	}
	if reopened.catalog.videoLinks()[videoKey{"456", "BVmain"}] != collection.Main {
		t.Fatal("former main did not become a member")
	}
	request(reopened, "PUT", collectionURL+"/main", `{"uid":"456","bvid":"BVmain"}`, 200)
	assertMarks(reopened)
	checkNote(reopened, collectionURL, "合集第一行\n合集第二行")
	if reopened.catalog.collectionTitles[id] != "第一条为主" {
		t.Fatal("changing the main video lost the collection title")
	}
	removeURL := collectionURL + "/remove"
	request(reopened, "POST", removeURL, `[{"uid":"123","bvid":"BVtwo"},{"uid":"456","bvid":"BVthree"}]`, 409)
	if len(reopened.catalog.links) != 3 {
		t.Fatal("invalid selection partially removed members")
	}
	request(reopened, "POST", removeURL, `[{"uid":"456","bvid":"BVmain"},{"uid":"123","bvid":"BVtwo"}]`, 200)
	verify := open(dir)
	group, err := verify.readVideoCollection(id)
	if err != nil || group.Title != "第一条为主" || len(group.Items) != 2 || group.Main != (videoKey{"123", "BVone"}) {
		t.Fatalf("unexpected persisted collection after removal: %+v, %v", group, err)
	}
	request(verify, "POST", removeURL, `[{"uid":"123","bvid":"BVthree"}]`, 200)
	request(verify, "POST", removeURL, `[{"uid":"123","bvid":"BVone"}]`, 200)
	request(verify, "GET", collectionURL, "", 404)
	for _, item := range []string{"123/videos/BVone", "123/videos/BVtwo", "123/videos/BVthree", "456/videos/BVmain"} {
		body := request(verify, "GET", "/api/creators/"+item, "", 200)
		if strings.Contains(body, "collectionId") || strings.Contains(body, "mergedInto") {
			t.Fatalf("removed video still grouped: %s", body)
		}
	}
	if _, err := verify.queue.db.Exec(`INSERT INTO video_game_matches(uid,bvid,title,game,search_title,model)
		VALUES('123','BVone','第一条','Example Game','','')`); err != nil {
		t.Fatal(err)
	}
	request(verify, "PUT", "/api/videos/interest", `{"videos":[{"uid":"123","bvid":"BVone"},{"uid":"123","bvid":"BVtwo"}],"interest":"like"}`, 400)
	detailURL := "/api/creators/123/videos/BVone"
	if body := request(verify, "GET", detailURL, "", 200); !strings.Contains(body, `"watched":false`) {
		t.Fatalf("failed bulk update changed viewing status: %s", body)
	}
	request(verify, "PUT", "/api/videos/interest", `{"videos":[{"uid":"123","bvid":"BVone"}],"interest":"like"}`, 200)
	request(verify, "PUT", "/api/videos/interest", `{"videos":[{"uid":"123","bvid":"BVone"}],"interest":""}`, 200)
	if body := request(verify, "GET", detailURL, "", 200); !strings.Contains(body, `"watched":true`) || !strings.Contains(body, `"interest":""`) {
		t.Fatalf("clearing interest did not preserve viewing status: %s", body)
	}
	imported := open(t.TempDir())
	request(imported, "POST", "/api/videos/import", data, 200)
	assertMarks(imported)
	checkNote(imported, collectionURL, "合集第一行\n合集第二行")
	request(imported, "PUT", collectionURL+"/note", `{"note":""}`, 200)
	checkNote(imported, collectionURL, "")
	checkNote(imported, memberURL, "=第一行,\n第二行")
	request(imported, "PUT", memberURL+"/note", `{"note":"本地备注"}`, 200)
	request(imported, "POST", "/api/videos/import?uid=123&mode=compatible", data, 200)
	checkNote(imported, memberURL, "本地备注")
	request(imported, "POST", "/api/videos/import", "uid,bvid,title,description,pic,author,length,created\n123,BVtwo,旧格式,,,,,0\n", 200)
	checkNote(imported, memberURL, "本地备注")
	request(imported, "PUT", memberURL+"/note", `{"note":""}`, 200)
	checkNote(imported, memberURL, "")
	checkLinks(imported)
	var importedCollection videoCollection
	body = request(imported, "GET", collectionURL, "", 200)
	if err := json.Unmarshal([]byte(body), &importedCollection); err != nil || importedCollection.ID != id ||
		importedCollection.Title != "修改后的合集" || importedCollection.Cover != "https://example.test/main-cover" || len(importedCollection.Members) != 3 {
		t.Fatalf("CSV did not restore the collection: %s", body)
	}
	request(imported, "POST", "/api/videos/import", "uid,bvid,title,description,pic,author,length,created\n123,BVone,Updated,,,,,0\n", 200)
	checkLinks(imported)
	request(imported, "POST", "/api/videos/import", "uid,bvid,title,description,pic,author,length,created,status,merged_into_uid,merged_into_bvid\n123,BVone,Updated,,,,,0,merged,456,BVmain\n", 200)
	checkLinks(imported)
	if imported.catalog.collectionTitles[id] != "修改后的合集" {
		t.Fatal("legacy CSV overwrote the collection title")
	}

	collision := open(t.TempDir())
	collision.catalog.byUID["123"].videos = []video{{BVID: "BVexisting"}, {BVID: "BVextra"}}
	request(collision, "POST", "/api/videos/merge", `{"sources":[{"uid":"123","bvid":"BVextra"}],"target":{"uid":"123","bvid":"BVexisting"}}`, 200)
	request(collision, "PUT", collectionURL+"/title", `{"title":"已有集合"}`, 200)
	request(collision, "POST", "/api/videos/import", data, 200)
	if collision.catalog.collectionTitles[id] != "已有集合" || collision.catalog.collections[videoKey{"456", "BVmain"}] == id {
		t.Fatal("import reused an occupied collection ID")
	}
}

func TestMigrateLegacyVideoLinks(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "queue.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE video_collections (id INTEGER PRIMARY KEY AUTOINCREMENT, main_uid TEXT NOT NULL,
		main_bvid TEXT NOT NULL, UNIQUE (main_uid, main_bvid));
		CREATE TABLE video_merges (uid TEXT, bvid TEXT, target_uid TEXT, target_bvid TEXT);
		INSERT INTO video_merges VALUES ('123', 'BVone', '456', 'BVmain'), ('123', 'BVtwo', '456', 'BVmain');`); err != nil {
		t.Fatal(err)
	}
	c := &catalog{}
	for i := 0; i < 2; i++ {
		if err := c.loadLinks(db); err != nil {
			t.Fatal(err)
		}
		main := videoKey{"456", "BVmain"}
		if len(c.collections) != 1 || c.collections[main] == 0 || len(c.links) != 2 || c.links[videoKey{"123", "BVtwo"}] != main {
			t.Fatalf("migration did not preserve the old group: %+v %+v", c.collections, c.links)
		}
	}
}
