package main

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestBilibiliSyncWithSession(t *testing.T) {
	for _, tc := range []struct {
		name    string
		code    int
		isLogin bool
	}{
		{name: "valid session", code: 0, isLogin: true},
		{name: "expired session", code: -101, isLogin: false},
		{name: "logged out", code: 0, isLogin: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bili, err := newBilibiliClient("SESSDATA=test%2Csession; buvid3=test-device")
			if err != nil {
				t.Fatal(err)
			}
			requests := 0
			bili.http.Transport = handlerTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.URL.Host != "api.bilibili.com" || r.Header.Get("Cookie") != "SESSDATA=test%2Csession; buvid3=test-device" {
					t.Fatal("request did not carry the session on the Bilibili API host")
				}
				switch r.URL.Path {
				case "/x/web-interface/nav":
					fmt.Fprintf(w, `{"code":%d,"data":{"isLogin":%t,"wbi_img":{"img_url":"https://example.test/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://example.test/4932caff0ff746eab6f01bf08b70ac45.png"}}}`, tc.code, tc.isLogin)
				case "/x/space/wbi/arc/search":
					q := r.URL.Query()
					if q.Get("web_location") != "333.1387" || q.Get("order_avoided") != "true" || q.Get("w_rid") == "" ||
						r.Referer() != "https://space.bilibili.com/123" || r.Header.Get("Origin") != "https://space.bilibili.com" {
						t.Fatal("request did not carry the expected space parameters")
					}
					fmt.Fprint(w, `{"code":0,"data":{"list":{"vlist":[{"bvid":"BV1234567890","title":"Example"}]},"page":{"count":1}}}`)
				default:
					t.Fatalf("unexpected request path %s", r.URL.Path)
				}
			})}
			run := newSyncRun(t.Context(), time.Minute)
			defer run.close()
			items, err := bili.videos(run, "123", nil, func(int, int) {})
			if tc.isLogin {
				if err != nil || len(items) != 1 || requests != 2 {
					t.Fatalf("signed-in sync returned %d items after %d requests: %v", len(items), requests, err)
				}
			} else if !errors.Is(err, errBiliLogin) || requests != 1 {
				t.Fatalf("invalid session made %d requests and returned %v", requests, err)
			}
		})
	}
}
