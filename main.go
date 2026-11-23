package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type app struct {
	catalog *catalog
	bili    bilibiliClient
	ai      aiClient
}

func main() {
	catalog, err := openCatalog(env("DATA_DIR", "data"), os.Getenv("BILI_CREATORS"))
	if err != nil {
		log.Fatal(err)
	}
	bili, err := newBilibiliClient(os.Getenv("BILI_COOKIE"))
	if err != nil {
		log.Fatal(err)
	}
	a := app{
		catalog: catalog,
		bili:    bili,
		ai: aiClient{
			http: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}},
			model: strings.TrimSpace(os.Getenv("AI_MODEL")), key: strings.TrimSpace(os.Getenv("AI_API_KEY")),
		},
	}
	if err := a.ai.configure(strings.TrimSpace(os.Getenv("AI_BASE_URL"))); err != nil {
		log.Fatal(err)
	}
	server := &http.Server{
		Addr: env("LISTEN_ADDR", "127.0.0.1:8080"), Handler: a.handler(env("WEB_DIR", "web/dist")),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 100 * time.Second, IdleTimeout: 60 * time.Second,
	}
	log.Printf("Bili2Wish listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func (a app) handler(webDir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "aiConfigured": a.ai.endpoint != ""})
	})
	mux.HandleFunc("GET /api/creators", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, a.catalog.status())
	})
	mux.HandleFunc("POST /api/creators/{uid}/sync", a.startSync)
	mux.HandleFunc("GET /api/creators/{uid}/videos", a.listVideos)
	mux.HandleFunc("POST /api/analyze", a.analyze)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "接口不存在")
	})
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err == nil {
		mux.Handle("GET /", http.FileServer(http.Dir(webDir)))
	}
	return http.NewCrossOriginProtection().Handler(mux)
}

func (a app) startSync(w http.ResponseWriter, r *http.Request) {
	err := a.catalog.startSync(r.PathValue("uid"), a.bili)
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, "UP 主未配置")
	case errors.Is(err, errSyncInProgress):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "running"})
	}
}

func (a app) listVideos(w http.ResponseWriter, r *http.Request) {
	videos, ok := a.catalog.videos(r.PathValue("uid"))
	if !ok {
		writeError(w, http.StatusNotFound, "UP 主未配置")
		return
	}
	const pageSize = 18
	page := 1
	if value := r.URL.Query().Get("page"); value != "" {
		var err error
		page, err = strconv.Atoi(value)
		if err != nil || page < 1 {
			writeError(w, http.StatusBadRequest, "页码必须为正整数")
			return
		}
	}
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if query != "" {
		filtered := []video{}
		for _, item := range videos {
			if strings.Contains(strings.ToLower(item.Title), query) || strings.Contains(strings.ToLower(item.BVID), query) {
				filtered = append(filtered, item)
			}
		}
		videos = filtered
	}
	pages := max(1, (len(videos)+pageSize-1)/pageSize)
	page = min(page, pages)
	start := (page - 1) * pageSize
	items := videos[start:min(start+pageSize, len(videos))]
	writeJSON(w, http.StatusOK, struct {
		Items []video `json:"items"`
		Page  int     `json:"page"`
		Pages int     `json:"pages"`
		Count int     `json:"count"`
	}{items, page, pages, len(videos)})
}

func (a app) analyze(w http.ResponseWriter, r *http.Request) {
	if a.ai.endpoint == "" {
		writeError(w, http.StatusServiceUnavailable, "请先配置 AI 服务")
		return
	}
	var input struct {
		UID        string `json:"uid"`
		BVID       string `json:"bvid"`
		Transcript string `json:"transcript"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.UID == "" || input.BVID == "" {
		writeError(w, http.StatusBadRequest, "请提供有效的 UID、BV 号和可选字幕")
		return
	}
	input.Transcript = strings.TrimSpace(input.Transcript)
	if utf8.RuneCountInString(input.Transcript) > 20000 {
		writeError(w, http.StatusBadRequest, "字幕或文字稿最多 20,000 字符")
		return
	}
	videos, _ := a.catalog.videos(input.UID)
	for _, item := range videos {
		if item.BVID == input.BVID {
			output, err := a.ai.analyze(r.Context(), item, input.Transcript)
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"output": output, "model": a.ai.model})
			return
		}
	}
	writeError(w, http.StatusNotFound, "同步目录中没有该视频")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Print(fmt.Errorf("write response: %w", err))
	}
}
