package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type app struct {
	catalog *catalog
	queue   *syncQueue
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
	a.queue, err = openSyncQueue(catalog, bili)
	if err != nil {
		log.Fatal(err)
	}
	go func(entries []creator) {
		for _, entry := range entries {
			a.queue.resolveCreatorName(context.Background(), entry)
		}
	}(catalog.status())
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
	mux.HandleFunc("POST /api/creators", a.addCreator)
	mux.HandleFunc("GET /api/queue", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, a.queue.status())
	})
	mux.HandleFunc("PUT /api/queue", a.setQueuePaused)
	mux.HandleFunc("POST /api/creators/{uid}/sync", a.startSync)
	mux.HandleFunc("GET /api/creators/{uid}/videos", a.listVideos)
	mux.HandleFunc("GET /api/creators/{uid}/videos/{bvid}", a.getVideo)
	mux.HandleFunc("PUT /api/creators/{uid}/videos/{bvid}/note", a.setVideoNote)
	mux.HandleFunc("GET /api/creators/{uid}/video-ids", a.listVideoIDs)
	mux.HandleFunc("GET /api/creators/{uid}/video-neighbors", a.videoNeighbors)
	mux.HandleFunc("GET /api/videos/export", a.exportVideos)
	mux.HandleFunc("POST /api/videos/import", a.importVideos)
	mux.HandleFunc("PUT /api/videos/interest", a.setGameInterest)
	mux.HandleFunc("PUT /api/videos/watched", a.setWatched)
	mux.HandleFunc("POST /api/videos/merge", a.mergeVideos)
	mux.HandleFunc("GET /api/video-collections/{id}", a.getVideoCollection)
	mux.HandleFunc("PUT /api/video-collections/{id}/note", a.setCollectionNote)
	mux.HandleFunc("POST /api/video-collections/{id}/remove", a.removeCollectionVideos)
	mux.HandleFunc("PUT /api/video-collections/{id}/title", a.setVideoCollectionTitle)
	mux.HandleFunc("PUT /api/video-collections/{id}/main", a.setVideoCollectionMain)
	mux.HandleFunc("POST /api/creators/{uid}/videos/{bvid}/stores", a.searchStores)
	mux.HandleFunc("POST /api/analyze", a.identifyGame)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "接口不存在")
	})
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err == nil {
		mux.HandleFunc("GET /videos/{uid}/{bvid}", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, filepath.Join(webDir, "index.html"))
		})
		mux.HandleFunc("GET /collections/{id}", func(w http.ResponseWriter, r *http.Request) {
			if id, err := strconv.ParseInt(r.PathValue("id"), 10, 64); err != nil || id <= 0 {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, filepath.Join(webDir, "index.html"))
		})
		mux.Handle("GET /", http.FileServer(http.Dir(webDir)))
	}
	return http.NewCrossOriginProtection().Handler(mux)
}

func (a app) addCreator(w http.ResponseWriter, r *http.Request) {
	var input struct {
		UID   string `json:"uid"`
		Label string `json:"label"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		writeError(w, http.StatusBadRequest, "请提供有效的 UP 主资料")
		return
	}
	input.UID, input.Label = strings.TrimSpace(input.UID), strings.TrimSpace(input.Label)
	if space, err := url.Parse(input.UID); err == nil && space.User == nil &&
		(space.Scheme == "https" || space.Scheme == "http") && strings.EqualFold(space.Host, "space.bilibili.com") {
		input.UID, _, _ = strings.Cut(strings.TrimPrefix(space.Path, "/"), "/")
	}
	if !validCreatorUID(input.UID) {
		writeError(w, http.StatusBadRequest, "请输入有效的 B 站 UID 或个人空间链接")
		return
	}
	if utf8.RuneCountInString(input.Label) > 100 {
		writeError(w, http.StatusBadRequest, "显示名称不能超过 100 个字符")
		return
	}
	entry, err := a.catalog.addCreator(a.queue.db, input.UID, input.Label)
	switch {
	case errors.Is(err, errCreatorExists):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		log.Printf("add creator: %v", err)
		writeError(w, http.StatusInternalServerError, "无法保存 UP 主")
	default:
		entry.Name = a.queue.resolveCreatorName(r.Context(), entry)
		writeJSON(w, http.StatusCreated, entry)
	}
}

func (a app) startSync(w http.ResponseWriter, r *http.Request) {
	status, err := a.queue.enqueue(r.PathValue("uid"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, "UP 主未配置")
	case errors.Is(err, errSyncInProgress):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		log.Printf("enqueue sync job: %v", err)
		writeError(w, http.StatusInternalServerError, "无法写入同步队列")
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"status": status})
	}
}

func (a app) setQueuePaused(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Paused *bool `json:"paused"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Paused == nil {
		writeError(w, http.StatusBadRequest, "请提供有效的队列暂停状态")
		return
	}
	status, err := a.queue.setPaused(*input.Paused)
	if err != nil {
		log.Printf("update sync queue state: %v", err)
		writeError(w, http.StatusInternalServerError, "无法保存队列状态")
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a app) filteredVideos(w http.ResponseWriter, r *http.Request, grouped bool) ([]videoRow, bool) {
	uid := r.PathValue("uid")
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	grouped = grouped || query != "" || r.URL.Query().Get("grouped") == "1"
	c := a.catalog
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry := c.byUID[uid]
	if entry == nil {
		writeError(w, http.StatusNotFound, "UP 主未配置")
		return nil, false
	}
	mainVideos := map[videoKey]video{}
	memberCounts := map[videoKey]int{}
	if grouped && len(c.collections) != 0 {
		for _, creator := range c.creators {
			for _, item := range creator.videos {
				key := videoKey{creator.UID, item.BVID}
				if c.collections[key] != 0 {
					mainVideos[key] = item
				}
			}
		}
		for _, main := range c.links {
			memberCounts[main]++
		}
	}
	rows := make([]videoRow, 0, len(entry.videos))
	seen := map[int64]bool{}
	for _, item := range entry.videos {
		key := videoKey{uid, item.BVID}
		row := c.videoRowLocked(key, item)
		if row.MergedInto != nil {
			key = *row.MergedInto
		}
		main := mainVideos[key]
		if query != "" && !videoMatches(item, query) && !videoMatches(main, query) && !strings.Contains(strings.ToLower(row.CollectionTitle), query) {
			continue
		}
		if grouped && row.CollectionID != 0 {
			if seen[row.CollectionID] {
				continue
			}
			seen[row.CollectionID] = true
			row.CollectionSize = 1 + memberCounts[key]
			if main.BVID != "" {
				row.video, row.UID = main, key.UID
				row.Status, row.MergedInto = "", nil
			}
		}
		rows = append(rows, row)
	}
	return rows, true
}

func (a app) getVideo(w http.ResponseWriter, r *http.Request) {
	key := videoKey{r.PathValue("uid"), r.PathValue("bvid")}
	c := a.catalog
	c.mu.RLock()
	item, found := c.findVideoLocked(key)
	row := c.videoRowLocked(key, item)
	defer c.mu.RUnlock()
	if !found {
		writeError(w, http.StatusNotFound, "找不到该视频的本地投稿记录")
		return
	}
	match, err := a.videoGameMatch(key, item.Title)
	if err != nil {
		log.Printf("read video game match: %v", err)
		writeError(w, http.StatusInternalServerError, "无法读取视频的游戏识别结果")
		return
	}
	var watched bool
	var interest string
	if row.CollectionID != 0 {
		err = a.queue.db.QueryRow("SELECT watched, interest FROM video_collections WHERE id=?", row.CollectionID).Scan(&watched, &interest)
	} else {
		err = a.queue.db.QueryRow("SELECT EXISTS(SELECT 1 FROM watched_videos WHERE uid=? AND bvid=?)", key.UID, key.BVID).Scan(&watched)
	}
	if err != nil {
		writeError(w, 500, "无法读取标记状态")
		return
	}
	if row.CollectionID == 0 && match != nil && match.Game != nil {
		if err := a.queue.db.QueryRow("SELECT COALESCE((SELECT interest FROM game_interests WHERE game=?),'')", *match.Game).Scan(&interest); err != nil {
			writeError(w, 500, "无法读取游戏兴趣度")
			return
		}
	}
	var note string
	if err := a.queue.db.QueryRow("SELECT COALESCE((SELECT note FROM video_notes WHERE uid=? AND bvid=?),'')", key.UID, key.BVID).Scan(&note); err != nil {
		writeError(w, 500, "无法读取备注")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		videoRow
		Note         string     `json:"note"`
		Interest     string     `json:"interest"`
		Watched      bool       `json:"watched"`
		GameMatch    *gameMatch `json:"gameMatch,omitempty"`
		AIConfigured bool       `json:"aiConfigured"`
	}{videoRow: row, Note: note, Interest: interest, Watched: watched, GameMatch: match, AIConfigured: a.ai.endpoint != ""})
}

func (c *catalog) markTargetsLocked(videos []videoKey, collectionID int64) (map[int64]bool, []videoKey, bool) {
	groups := map[int64]bool{}
	if collectionID != 0 {
		for _, id := range c.collections {
			if id == collectionID {
				groups[id] = true
				break
			}
		}
		if !groups[collectionID] {
			return nil, nil, false
		}
	}
	var singles []videoKey
	for _, key := range videos {
		if !c.hasVideoLocked(key) {
			return nil, nil, false
		}
		main := key
		if target, ok := c.links[key]; ok {
			main = target
		}
		if id := c.collections[main]; id != 0 {
			groups[id] = true
		} else {
			singles = append(singles, key)
		}
	}
	return groups, singles, true
}

func (a app) setWatched(w http.ResponseWriter, r *http.Request) {
	var input struct {
		CollectionID int64
		Videos       []videoKey
		Watched      *bool
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&input); err != nil || input.Watched == nil || (len(input.Videos) == 0 && input.CollectionID == 0) {
		writeError(w, 400, "请选择视频和观看状态")
		return
	}
	c := a.catalog
	c.mu.RLock()
	defer c.mu.RUnlock()
	groups, singles, ok := a.catalog.markTargetsLocked(input.Videos, input.CollectionID)
	if !ok {
		writeError(w, 404, "找不到所选视频或合集")
		return
	}
	tx, err := a.queue.db.Begin()
	if err != nil {
		writeError(w, 500, "无法保存观看状态")
		return
	}
	defer tx.Rollback()
	for id := range groups {
		if _, err := tx.Exec("UPDATE video_collections SET watched=? WHERE id=?", *input.Watched, id); err != nil {
			writeError(w, 500, "无法保存合集标记")
			return
		}
	}
	query := "DELETE FROM watched_videos WHERE uid=? AND bvid=?"
	if *input.Watched {
		query = "INSERT OR IGNORE INTO watched_videos(uid,bvid) VALUES(?,?)"
	}
	for _, key := range singles {
		if _, err := tx.Exec(query, key.UID, key.BVID); err != nil {
			writeError(w, 500, "无法保存观看状态")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeError(w, 500, "无法保存观看状态")
		return
	}
	writeJSON(w, 200, map[string]bool{"watched": *input.Watched})
}

func validInterest(value string) bool {
	switch value {
	case "", "like", "normal", "dislike", "owned":
		return true
	}
	return false
}

func (a app) setGameInterest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		CollectionID int64
		Videos       []videoKey
		Interest     *string
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&input); err != nil || input.Interest == nil || (len(input.Videos) == 0 && input.CollectionID == 0) {
		writeError(w, 400, "请选择视频和兴趣度")
		return
	}
	if !validInterest(*input.Interest) {
		writeError(w, 400, "无效的兴趣度")
		return
	}
	a.catalog.mu.RLock()
	defer a.catalog.mu.RUnlock()
	groups, singles, ok := a.catalog.markTargetsLocked(input.Videos, input.CollectionID)
	if !ok {
		writeError(w, 404, "找不到所选视频或合集")
		return
	}
	tx, err := a.queue.db.Begin()
	if err != nil {
		writeError(w, 500, "无法保存游戏兴趣度")
		return
	}
	defer tx.Rollback()
	markWatched := *input.Interest != ""
	for id := range groups {
		if _, err := tx.Exec("UPDATE video_collections SET interest=?, watched=CASE WHEN ? THEN 1 ELSE watched END WHERE id=?", *input.Interest, markWatched, id); err != nil {
			writeError(w, 500, "无法保存合集标记")
			return
		}
	}
	games := map[string]bool{}
	for _, key := range singles {
		v, found := a.catalog.findVideoLocked(key)
		if !found {
			writeError(w, 404, "找不到视频 "+key.BVID)
			return
		}
		var game string
		err := tx.QueryRow("SELECT COALESCE((SELECT game FROM video_game_matches WHERE uid=? AND bvid=? AND title=?),'')", key.UID, key.BVID, v.Title).Scan(&game)
		if err != nil {
			writeError(w, 500, "无法读取游戏名称")
			return
		}
		if game == "" {
			writeError(w, 400, "请先识别游戏："+key.BVID)
			return
		}
		games[game] = true
		if markWatched {
			if _, err := tx.Exec("INSERT OR IGNORE INTO watched_videos(uid,bvid) VALUES(?,?)", key.UID, key.BVID); err != nil {
				writeError(w, 500, "无法保存观看状态")
				return
			}
		}
	}
	for game := range games {
		if *input.Interest == "" {
			_, err = tx.Exec("DELETE FROM game_interests WHERE game=?", game)
		} else {
			_, err = tx.Exec("INSERT INTO game_interests(game,interest) VALUES(?,?) ON CONFLICT(game) DO UPDATE SET interest=excluded.interest", game, *input.Interest)
		}
		if err != nil {
			writeError(w, 500, "无法保存游戏兴趣度")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeError(w, 500, "无法保存游戏兴趣度")
		return
	}
	writeJSON(w, 200, struct {
		Interest string `json:"interest"`
		Watched  bool   `json:"watched,omitempty"`
	}{Interest: *input.Interest, Watched: markWatched})
}

func videoMatches(item video, query string) bool {
	return strings.Contains(strings.ToLower(item.Title), query) || strings.Contains(strings.ToLower(item.BVID), query)
}

func (a app) listVideoIDs(w http.ResponseWriter, r *http.Request) {
	videos, ok := a.filteredVideos(w, r, false)
	if !ok {
		return
	}
	if r.URL.Query().Get("keys") == "1" {
		keys := make([]videoKey, 0, len(videos))
		for _, item := range videos {
			keys = append(keys, videoKey{item.UID, item.BVID})
		}
		writeJSON(w, http.StatusOK, keys)
		return
	}
	ids := make([]string, 0, len(videos))
	for _, item := range videos {
		ids = append(ids, item.BVID)
	}
	writeJSON(w, http.StatusOK, ids)
}

const videoPageSize = 18

func (a app) videoNeighbors(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	bvid := params.Get("bvid")
	collectionID := params.Get("collectionId")
	videos, ok := a.filteredVideos(w, r, true)
	if !ok {
		return
	}

	type neighbor struct {
		UID          string `json:"uid"`
		BVID         string `json:"bvid"`
		CollectionID int64  `json:"collectionId,omitempty"`
		Title        string `json:"title"`
		Page         int    `json:"page"`
	}
	at := func(index int) *neighbor {
		if index < 0 || index >= len(videos) {
			return nil
		}
		item := videos[index]
		title := item.Title
		if item.CollectionTitle != "" {
			title = item.CollectionTitle
		}
		return &neighbor{item.UID, item.BVID, item.CollectionID, title, index/videoPageSize + 1}
	}
	var result struct {
		Previous *neighbor `json:"previous"`
		Next     *neighbor `json:"next"`
		Page     int       `json:"page,omitempty"`
	}
	for index, item := range videos {
		if collectionID != "" {
			if item.CollectionID == 0 || strconv.FormatInt(item.CollectionID, 10) != collectionID {
				continue
			}
		} else if item.CollectionID != 0 || item.BVID != bvid {
			continue
		}
		result.Previous = at(index - 1)
		result.Next = at(index + 1)
		result.Page = index/videoPageSize + 1
		break
	}
	writeJSON(w, http.StatusOK, result)
}

type videoListItem struct {
	videoRow
	Watched  bool   `json:"watched"`
	Interest string `json:"interest"`
}

func (a app) videoListItems(ctx context.Context, videos []videoRow) ([]videoListItem, error) {
	items := make([]videoListItem, len(videos))
	if len(items) == 0 {
		return items, nil
	}
	args := make([]any, 0, 5*len(videos))
	for i, row := range videos {
		items[i].videoRow = row
		args = append(args, i, row.UID, row.BVID, row.Title, row.CollectionID)
	}
	values := "(?, ?, ?, ?, ?)" + strings.Repeat(", (?, ?, ?, ?, ?)", len(items)-1)
	rows, err := a.queue.db.QueryContext(ctx, `
		WITH page(position, uid, bvid, title, collection_id) AS (VALUES `+values+`)
		SELECT p.position, COALESCE(c.watched, w.bvid IS NOT NULL),
			COALESCE(c.interest, i.interest, '')
		FROM page p
		LEFT JOIN video_collections c ON c.id = p.collection_id
		LEFT JOIN watched_videos w ON p.collection_id = 0 AND w.uid = p.uid AND w.bvid = p.bvid
		LEFT JOIN video_game_matches m ON p.collection_id = 0 AND m.uid = p.uid AND m.bvid = p.bvid AND m.title = p.title
		LEFT JOIN game_interests i ON i.game = m.game`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var position int
		var marks collectionMarks
		if err := rows.Scan(&position, &marks.Watched, &marks.Interest); err != nil {
			return nil, err
		}
		items[position].Watched, items[position].Interest = marks.Watched, marks.Interest
	}
	return items, rows.Err()
}

func (a app) listVideos(w http.ResponseWriter, r *http.Request) {
	videos, ok := a.filteredVideos(w, r, false)
	if !ok {
		return
	}
	page := 1
	if value := r.URL.Query().Get("page"); value != "" {
		var err error
		page, err = strconv.Atoi(value)
		if err != nil || page < 1 {
			writeError(w, http.StatusBadRequest, "页码必须为正整数")
			return
		}
	}
	pages := max(1, (len(videos)+videoPageSize-1)/videoPageSize)
	page = min(page, pages)
	start := (page - 1) * videoPageSize
	items, err := a.videoListItems(r.Context(), videos[start:min(start+videoPageSize, len(videos))])
	if err != nil {
		log.Printf("read video list marks: %v", err)
		writeError(w, http.StatusInternalServerError, "无法读取视频列表的标记状态")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items []videoListItem `json:"items"`
		Page  int             `json:"page"`
		Pages int             `json:"pages"`
		Count int             `json:"count"`
	}{items, page, pages, len(videos)})
}

func (a app) identifyGame(w http.ResponseWriter, r *http.Request) {
	if a.ai.endpoint == "" {
		writeError(w, http.StatusServiceUnavailable, "请先配置 AI 服务")
		return
	}
	var input struct {
		UID  string `json:"uid"`
		BVID string `json:"bvid"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.UID == "" || input.BVID == "" {
		writeError(w, http.StatusBadRequest, "请提供有效的 UID 和 BV 号")
		return
	}
	key := videoKey{input.UID, input.BVID}
	videos, _ := a.catalog.videos(input.UID)
	for _, item := range videos {
		if item.BVID == input.BVID {
			match, err := a.ai.identifyGame(r.Context(), item.Title)
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			if err := a.saveVideoGameMatch(key, item.Title, match); err != nil {
				log.Printf("save video game match: %v", err)
				writeError(w, http.StatusInternalServerError, "无法保存游戏识别结果")
				return
			}
			writeJSON(w, http.StatusOK, match)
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
