package main

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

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
