package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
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
	a := open(dir)
	a.catalog.byUID["123"].videos = []video{{BVID: "BVone"}, {BVID: "BVtwo"}, {BVID: "BVthree"}}
	a.catalog.byUID["456"].videos = []video{{BVID: "BVmain"}}
	request := func(a app, method, path, body string, want int) string {
		t.Helper()
		response := httptest.NewRecorder()
		a.handler(dir).ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
		if response.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, response.Code, want, response.Body.String())
		}
		return response.Body.String()
	}
	request(a, "POST", "/api/videos/merge", `{"sources":[{"uid":"123","bvid":"BVone"},{"uid":"123","bvid":"BVtwo"}],"target":{"uid":"123","bvid":"BVthree"}}`, 200)
	request(a, "POST", "/api/videos/merge", `{"sources":[{"uid":"123","bvid":"BVthree"}],"target":{"uid":"456","bvid":"BVmain"}}`, 200)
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
	var listing struct{ Items []videoRow }
	body := request(a, "GET", "/api/creators/123/videos", "", 200)
	if err := json.Unmarshal([]byte(body), &listing); err != nil || len(listing.Items) != 3 ||
		listing.Items[0].BVID != "BVone" || listing.Items[0].Status != "merged" || listing.Items[0].MergedInto == nil {
		t.Fatalf("merged state is missing from listing: %s", body)
	}
	data := request(a, "GET", "/api/videos/export", "", 200)
	if err := a.queue.db.Close(); err != nil {
		t.Fatal(err)
	}
	checkLinks(open(dir))
	imported := open(t.TempDir())
	request(imported, "POST", "/api/videos/import", data, 200)
	checkLinks(imported)
	request(imported, "POST", "/api/videos/import", "uid,bvid,title,description,pic,author,length,created\n123,BVone,Updated,,,,,0\n", 200)
	checkLinks(imported)
}
