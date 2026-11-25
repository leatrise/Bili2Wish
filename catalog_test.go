package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAddCreatorRestoresCatalogAndQueue(t *testing.T) {
	const uid = "9007199254740993"
	dir := t.TempDir()
	open := func(configured string) app {
		t.Helper()
		c, err := openCatalog(dir, configured)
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
	a := open("123:预设 UP 主")
	handler := a.handler(dir)
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	for _, body := range []string{
		`{"uid":"0"}`, `{"uid":"00123"}`, `{"uid":456}`, `{"uid":"https://example.test/456"}`, `{"uid":"456"}{}`,
	} {
		request("POST", "/api/creators", body, http.StatusBadRequest)
	}
	request("POST", "/api/creators", `{"uid":"123"}`, http.StatusConflict)
	w := request("POST", "/api/creators", `{"uid":" https://space.bilibili.com/`+uid+`/video?from=search ","label":" 新 UP 主 "}`, http.StatusCreated)
	var added creator
	if err := json.Unmarshal(w.Body.Bytes(), &added); err != nil || added.UID != uid || added.Label != "新 UP 主" || added.Status != "idle" {
		t.Fatalf("unexpected added creator: %+v (%v)", added, err)
	}
	request("POST", "/api/creators", `{"uid":"`+uid+`","label":"重复"}`, http.StatusConflict)
	request("GET", "/api/creators/"+uid+"/videos", "", http.StatusOK)
	if err := a.catalog.save(uid, snapshot{SyncedAt: time.Now(), Videos: []video{{BVID: "BVexample"}}}); err != nil {
		t.Fatal(err)
	}
	request("PUT", "/api/queue", `{"paused":true}`, http.StatusOK)
	request("POST", "/api/creators/"+uid+"/sync", "", http.StatusAccepted)
	if err := a.queue.db.Close(); err != nil {
		t.Fatal(err)
	}

	a = open("123:预设 UP 主")
	handler = a.handler(dir)
	w = request("GET", "/api/creators", "", http.StatusOK)
	var entries []creator
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil || len(entries) != 2 ||
		entries[0].UID != "123" || entries[0].Label != "预设 UP 主" ||
		entries[1].UID != uid || entries[1].Label != added.Label || entries[1].Status != "queued" || entries[1].Count != 1 {
		t.Fatalf("unexpected restored catalog: %+v (%v)", entries, err)
	}
	if state := a.queue.status(); state != (queueStatus{Paused: true, Pending: 1}) {
		t.Fatalf("unexpected restored queue: %+v", state)
	}
}

func TestCreatorNamesFromProfileAndSavedVideos(t *testing.T) {
	dir := t.TempDir()
	if err := (&catalog{dir: dir}).save("456", snapshot{
		SyncedAt: time.Now(), Videos: []video{{BVID: "BVexample"}, {BVID: "BVauthor", Author: " 投稿作者 "}},
	}); err != nil {
		t.Fatal(err)
	}
	var lookedUp []string
	bili := bilibiliClient{http: &http.Client{Transport: handlerTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/card" {
			t.Fatalf("unexpected profile path: %s", r.URL.Path)
		}
		uid := r.URL.Query().Get("mid")
		lookedUp = append(lookedUp, uid)
		if uid == "789" {
			http.Error(w, "rate limited", http.StatusPreconditionFailed)
			return
		}
		fmt.Fprintf(w, `{"code":0,"data":{"card":{"name":" 昵称 %s "}}}`, uid)
	})}}, base: "https://example.test"}
	open := func() app {
		t.Helper()
		c, err := openCatalog(dir, "123,456")
		if err != nil {
			t.Fatal(err)
		}
		q, err := openSyncQueue(c, bili)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = q.db.Close() })
		return app{catalog: c, queue: q}
	}
	a := open()
	for _, entry := range a.catalog.status() {
		a.queue.resolveCreatorName(t.Context(), entry)
	}
	for _, test := range []struct{ body, name, label string }{
		{`{"uid":"234"}`, "昵称 234", ""},
		{`{"uid":"789"}`, "", ""},
		{`{"uid":"567","label":"自定义"}`, "", "自定义"},
	} {
		w := httptest.NewRecorder()
		a.handler(dir).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/creators", strings.NewReader(test.body)))
		var entry creator
		if err := json.Unmarshal(w.Body.Bytes(), &entry); err != nil || w.Code != http.StatusCreated || entry.Name != test.name || entry.Label != test.label {
			t.Fatalf("unexpected response for %s: %d %s (%v)", test.body, w.Code, w.Body.String(), err)
		}
	}
	if !slices.Equal(lookedUp, []string{"123", "234", "789"}) {
		t.Fatalf("unexpected upstream lookups: %v", lookedUp)
	}
	if err := a.queue.db.Close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	wantNames := []string{"昵称 123", "投稿作者", "昵称 234", "", ""}
	var names []string
	for _, entry := range a.catalog.status() {
		names = append(names, entry.Name)
	}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("restored names %q, want %q", names, wantNames)
	}
}

func TestCatalogPreservesCompleteSnapshotWhenNextSyncIsRejected(t *testing.T) {
	var rejectPageTwo atomic.Bool
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/web-interface/nav" {
			fmt.Fprint(w, `{"code":-101,"data":{"wbi_img":{"img_url":"https://example.test/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://example.test/4932caff0ff746eab6f01bf08b70ac45.png"}}}`)
			return
		}
		query := r.URL.Query()
		if r.URL.Path != "/x/space/wbi/arc/search" || query.Get("mid") != "123" || query.Get("w_rid") == "" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		var items []video
		total := biliPageSize + 1
		switch query.Get("pn") {
		case "1":
			if rejectPageTwo.Load() {
				items = append(items, video{BVID: "BVnewvideo01", Title: "New video"})
				total++
			}
			for i := 0; len(items) < biliPageSize; i++ {
				items = append(items, video{BVID: fmt.Sprintf("BV%010d", i), Title: "First page"})
			}
		case "2":
			if rejectPageTwo.Load() {
				http.Error(w, "rate limited", http.StatusPreconditionFailed)
				return
			}
			items = []video{{BVID: "BVlastvideo1", Title: "Last page"}}
		default:
			http.Error(w, "unexpected page", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"list": map[string]any{"vlist": items}, "page": map[string]int{"count": total},
		}})
	})
	client := &http.Client{Transport: handlerTransport{upstream}}
	bili := bilibiliClient{http: client, base: "https://example.test"}
	dir := t.TempDir()
	c, err := openCatalog(dir, "123:示例 UP 主")
	if err != nil {
		t.Fatal(err)
	}
	queue, err := openSyncQueue(c, bili)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.db.Close()
	if _, err := queue.enqueue("123"); err != nil {
		t.Fatal(err)
	}
	first := awaitSync(t, c)
	if first.Status != "ready" || first.Count != biliPageSize+1 || first.SyncedAt == nil {
		t.Fatalf("unexpected first sync: %+v", first)
	}
	rejectPageTwo.Store(true)
	if _, err := queue.enqueue("123"); err != nil {
		t.Fatal(err)
	}
	second := awaitSync(t, c)
	if second.Status != "error" || second.Count != first.Count || second.Fetched != 1 || second.Total == nil || *second.Total != 1 || second.SyncedAt == nil || !first.SyncedAt.Equal(*second.SyncedAt) {
		t.Fatalf("failed sync replaced the complete catalog: %+v", second)
	}
	restarted, err := openCatalog(dir, "123")
	if err != nil {
		t.Fatal(err)
	}
	items, _ := restarted.videos("123")
	if len(items) != first.Count || items[len(items)-1].Title != "Last page" {
		t.Fatalf("restart failed to load the complete snapshot: %d videos", len(items))
	}
}

func TestCatalogIncrementalSyncStopsAtKnownPage(t *testing.T) {
	for _, estimated := range []int{0, biliPageSize} {
		t.Run(fmt.Sprintf("estimate %d", estimated), func(t *testing.T) {
			existing := make([]video, 2*biliPageSize)
			for i := range existing {
				existing[i] = video{BVID: fmt.Sprintf("BV%010d", i), Title: "Saved title", PublishedAt: int64(len(existing) - i)}
			}
			newVideo := video{BVID: "BVnewvideo01", Title: "New video", PublishedAt: int64(len(existing) + 1)}
			var pages atomic.Int32
			upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/x/web-interface/nav" {
					fmt.Fprint(w, `{"code":-101,"data":{"wbi_img":{"img_url":"https://example.test/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://example.test/4932caff0ff746eab6f01bf08b70ac45.png"}}}`)
					return
				}
				pages.Add(1)
				var items []video
				switch r.URL.Query().Get("pn") {
				case "1":
					items = append([]video{newVideo}, existing[:biliPageSize-1]...)
					items[1].Title = "Upstream title"
				case "2":
					items = existing[biliPageSize-1 : len(existing)-1]
				default:
					http.Error(w, "unexpected page", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
					"list": map[string]any{"vlist": items}, "page": map[string]int{"count": len(existing) + estimated},
				}})
			})
			bili := bilibiliClient{http: &http.Client{Transport: handlerTransport{upstream}}, base: "https://example.test"}
			dir := t.TempDir()
			if err := (&catalog{dir: dir}).save("123", snapshot{SyncedAt: time.Now(), Videos: existing}); err != nil {
				t.Fatal(err)
			}
			c, err := openCatalog(dir, "123")
			if err != nil {
				t.Fatal(err)
			}
			queue, err := openSyncQueue(c, bili)
			if err != nil {
				t.Fatal(err)
			}
			defer queue.db.Close()
			if _, err := queue.enqueue("123"); err != nil {
				t.Fatal(err)
			}
			entry := awaitSync(t, c)
			if entry.Status != "ready" || entry.Count != len(existing)+1 || entry.Fetched != 1 || entry.Total == nil || *entry.Total != estimated || pages.Load() != 2 {
				t.Fatalf("unexpected incremental sync after %d pages: %+v", pages.Load(), entry)
			}
			restarted, err := openCatalog(dir, "123")
			if err != nil {
				t.Fatal(err)
			}
			items, _ := restarted.videos("123")
			if len(items) != len(existing)+1 || items[0] != newVideo || !slices.Equal(items[1:], existing) {
				t.Fatalf("reloaded catalog did not preserve all existing videos and add the new video")
			}
			if _, err := queue.enqueue("123"); err != nil {
				t.Fatal(err)
			}
			entry = awaitSync(t, c)
			if entry.Status != "ready" || entry.Count != len(items) || entry.Fetched != 0 || pages.Load() != 3 {
				t.Fatalf("sync with an already known first page made %d requests in total: %+v", pages.Load(), entry)
			}
		})
	}
}

type handlerTransport struct{ http.Handler }

func (h handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, r)
	return recorder.Result(), nil
}

func awaitSync(t *testing.T, c *catalog) creator {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		entry := c.status()[0]
		if entry.Status != "running" {
			return entry
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("synchronization failed to finish")
	return creator{}
}
