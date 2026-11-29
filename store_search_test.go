package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestStoreSearchOnlyAcceptsVerifiedRegionalProductPages(t *testing.T) {
	previous := storeHTTP
	defer func() { storeHTTP = previous }()
	const product = "HP0001-CUSA12345_00-1234567890123456"
	var checked int
	storeHTTP = &http.Client{Transport: handlerTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Host {
		case "www.bing.com":
			fmt.Fprintf(w, `<rss><channel>
 <item><link>https://example.com/en-hk/product/%[1]s</link></item>
 <item><link>https://store.playstation.com/en-us/product/%[1]s</link></item>
 <item><link>https://store.playstation.com/en-hk/search/game</link></item>
 <item><link>https://store.playstation.com/en-hk/product/%[1]s</link></item>
 </channel></rss>`, product)
		case "store.playstation.com":
			if r.URL.Path != "/en-hk/product/"+product {
				t.Fatalf("unexpected page %s", r.URL)
			}
			checked++
			fmt.Fprint(w, "<title>Game &amp; More</title>")
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
	})}}
	for _, s := range storeSources {
		if s.name != "PlayStation" {
			continue
		}
		got, err := s.search(context.Background(), "Game & More")
		if err != nil || checked != 1 || len(got) != 1 || got[0].Name != "Game & More" || got[0].ID != product {
			t.Fatalf("unexpected search result: %+v (%v)", got, err)
		}
		return
	}
	t.Fatal("PlayStation search missing")
}
