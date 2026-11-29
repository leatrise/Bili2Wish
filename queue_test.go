package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestMigrateGameInterests(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE game_interests (game TEXT PRIMARY KEY, interest TEXT NOT NULL CHECK(interest IN ('like','dislike','owned')));
		INSERT INTO game_interests VALUES ('Old game', 'owned')`); err != nil {
		t.Fatal(err)
	}
	if err := migrateGameInterests(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO game_interests VALUES ('New game', 'normal')"); err != nil {
		t.Fatal(err)
	}
	if err := migrateGameInterests(db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM game_interests WHERE (game,interest) IN (('Old game','owned'),('New game','normal'))").Scan(&count); err != nil || count != 2 {
		t.Fatalf("interests after reopening: count=%d err=%v", count, err)
	}
}

func TestSyncQueuePausesInFlightPageAndResumesIt(t *testing.T) {
	requests := make(chan string, 8)
	canceled := make(chan struct{})
	var pageTwoAttempts atomic.Int32
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/web-interface/nav" {
			requests <- "nav"
			fmt.Fprint(w, `{"code":-101,"data":{"wbi_img":{"img_url":"https://example.test/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://example.test/4932caff0ff746eab6f01bf08b70ac45.png"}}}`)
			return
		}
		page := r.URL.Query().Get("pn")
		requests <- page
		if page == "2" && pageTwoAttempts.Add(1) == 1 {
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-t.Context().Done():
			}
			http.Error(w, "request canceled", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"code":0,"data":{"list":{"vlist":[{"bvid":"BVpage%s"}]},"page":{"count":2}}}`, page)
	})
	bili := bilibiliClient{http: &http.Client{Transport: handlerTransport{upstream}}, base: "https://example.test"}
	c, err := openCatalog(t.TempDir(), "123")
	if err != nil {
		t.Fatal(err)
	}
	q, err := openSyncQueue(c, bili)
	if err != nil {
		t.Fatal(err)
	}
	defer q.db.Close()
	checkRequest := func(want string) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("expected request %q, got %q", want, got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("expected request %q", want)
		}
	}
	if _, err := q.enqueue("123"); err != nil {
		t.Fatal(err)
	}
	checkRequest("nav")
	checkRequest("1")
	checkRequest("2")
	if state, err := q.setPaused(true); err != nil || !state.Paused || state.Running {
		t.Fatalf("could not pause active sync: %+v, %v", state, err)
	}
	defer func() {
		if q.status().Paused {
			_, _ = q.setPaused(false)
		}
	}()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("the in-flight page was not canceled")
	}
	if entry := c.status()[0]; entry.Status != "paused" || entry.Fetched != 1 || entry.Total == nil || *entry.Total != 2 {
		t.Fatalf("paused job lost page progress: %+v", entry)
	}
	if _, err := q.enqueue("123"); !errors.Is(err, errSyncInProgress) {
		t.Fatalf("paused job could be queued twice: %v", err)
	}
	select {
	case request := <-requests:
		t.Fatalf("sent %q while paused", request)
	case <-time.After(30 * time.Millisecond):
	}
	if _, err := q.setPaused(false); err != nil {
		t.Fatal(err)
	}
	checkRequest("nav")
	checkRequest("2")
	if entry := awaitSync(t, c); entry.Status != "ready" || entry.Count != 2 {
		t.Fatalf("resumed job did not finish: %+v", entry)
	}
}

func TestSyncQueueRestoresPauseAndPendingJobs(t *testing.T) {
	started := make(chan string, 2)
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/web-interface/nav" {
			fmt.Fprint(w, `{"code":-101,"data":{"wbi_img":{"img_url":"https://example.test/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://example.test/4932caff0ff746eab6f01bf08b70ac45.png"}}}`)
			return
		}
		started <- r.URL.Query().Get("mid")
		fmt.Fprint(w, `{"code":0,"data":{"list":{"vlist":[]},"page":{"count":0}}}`)
	})
	bili := bilibiliClient{http: &http.Client{Transport: handlerTransport{upstream}}, base: "https://example.test"}
	dir := t.TempDir()
	open := func() *syncQueue {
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
		return q
	}

	q := open()
	if q.status().Paused {
		t.Fatal("new queue should be enabled")
	}
	if _, err := q.setPaused(true); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"456", "123"} {
		if status, err := q.enqueue(uid); status != "queued" || err != nil {
			t.Fatalf("paused queue returned %q: %v", status, err)
		}
	}
	if _, err := q.enqueue("456"); !errors.Is(err, errSyncInProgress) {
		t.Fatalf("duplicate job was not rejected: %v", err)
	}
	if err := q.db.Close(); err != nil {
		t.Fatal(err)
	}

	q = open()
	if state := q.status(); state != (queueStatus{Paused: true, Pending: 2}) {
		t.Fatalf("restored queue status: %+v", state)
	}
	if _, err := q.setPaused(false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"456", "123"} {
		select {
		case uid := <-started:
			if uid != want {
				t.Fatalf("ran UID %s, wanted %s", uid, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("UID %s did not run after resuming", want)
		}
	}
	for deadline := time.Now().Add(2 * time.Second); q.status().Running && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if state := q.status(); state != (queueStatus{}) {
		t.Fatalf("queue did not finish: %+v", state)
	}
	if err := q.db.Close(); err != nil {
		t.Fatal(err)
	}
	if state := open().status(); state != (queueStatus{}) {
		t.Fatalf("restarted queue did not retain the resumed state: %+v", state)
	}
}
