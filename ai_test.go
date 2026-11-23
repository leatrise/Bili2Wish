package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIdentifyGameFromSyncedTitle(t *testing.T) {
	for _, tc := range []struct {
		name       string
		title      string
		completion string
		status     int
		game       string
	}{
		{"recognized", "【塞尔达传说 王国之泪】入门攻略", `{"game":"塞尔达传说：王国之泪","searchTitle":"The Legend of Zelda: Tears of the Kingdom"}`, http.StatusOK, `"塞尔达传说：王国之泪"`},
		{"unclear", "今天终于通关了", `{"game":null}`, http.StatusOK, "null"},
		{"invalid response", "今天终于通关了", `{"summary":"内容摘要"}`, http.StatusBadGateway, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := &creator{videos: []video{{
				BVID: "BV1234567890", Title: tc.title, Description: "omitted description", Author: "omitted author",
			}}}
			provider := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload struct {
					Messages []struct {
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if len(payload.Messages) != 2 || payload.Messages[0].Role != "system" ||
					payload.Messages[1].Role != "user" || payload.Messages[1].Content != tc.title {
					t.Fatalf("AI must receive only the synced title as user content: %+v", payload.Messages)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{"message": map[string]string{"content": tc.completion}}},
				})
			})
			a := app{
				catalog: &catalog{dir: t.TempDir(), byUID: map[string]*creator{"123": entry}},
				ai: aiClient{
					http:     &http.Client{Transport: handlerTransport{provider}},
					endpoint: "https://example.test/v1/chat/completions",
					model:    "test-model",
				},
			}
			queue, err := openSyncQueue(a.catalog, bilibiliClient{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = queue.db.Close() })
			a.queue = queue
			request := httptest.NewRequest(http.MethodPost, "/api/analyze", strings.NewReader(
				`{"uid":"123","bvid":"BV1234567890","transcript":"omitted transcript"}`,
			))
			recorder := httptest.NewRecorder()
			a.handler(t.TempDir()).ServeHTTP(recorder, request)
			if recorder.Code != tc.status {
				t.Fatalf("unexpected status %d: %s", recorder.Code, recorder.Body.String())
			}
			if tc.status == http.StatusOK {
				var result struct {
					Game json.RawMessage `json:"game"`
				}
				if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil || string(result.Game) != tc.game {
					t.Fatalf("unexpected game result: %s", recorder.Body.String())
				}
				if err := queue.db.Close(); err != nil {
					t.Fatal(err)
				}
				reopened, err := openSyncQueue(a.catalog, bilibiliClient{})
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.db.Close()
				a.queue, a.ai.endpoint = reopened, ""
				detail := httptest.NewRecorder()
				a.handler(t.TempDir()).ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/api/creators/123/videos/BV1234567890", nil))
				var saved struct {
					GameMatch struct {
						Game         json.RawMessage
						SearchTitle  string
						PlatformKeys platformSearchKeys
					} `json:"gameMatch"`
				}
				if err := json.Unmarshal(detail.Body.Bytes(), &saved); detail.Code != http.StatusOK || err != nil || string(saved.GameMatch.Game) != tc.game {
					t.Fatalf("game match was not retained: %d %s", detail.Code, detail.Body.String())
				}
				if tc.name == "recognized" && saved.GameMatch.SearchTitle != "The Legend of Zelda: Tears of the Kingdom" {
					t.Fatalf("the official search name was not retained: %+v", saved.GameMatch)
				}
				if tc.name == "recognized" && saved.GameMatch.PlatformKeys.Steam != saved.GameMatch.SearchTitle {
					t.Fatal("official title was not saved as the default platform parameter")
				}
			}
		})
	}
}
