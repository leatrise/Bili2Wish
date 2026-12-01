package main

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (a app) importVideos(w http.ResponseWriter, r *http.Request) {
	creatorUID, ok := csvCreatorUID(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	mode := query.Get("mode")
	if query.Has("mode") && (len(query["mode"]) != 1 || (mode != "overwrite" && mode != "compatible")) {
		writeError(w, http.StatusBadRequest, "请选择覆盖或兼容导入")
		return
	}
	data, err := readVideoCSV(http.MaxBytesReader(w, r.Body, 64<<20), creatorUID, creatorUID == "" || mode != "")
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			writeError(w, http.StatusRequestEntityTooLarge, "CSV 文件不能超过 64 MiB")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	groups := data.videos
	c := a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if creatorUID != "" && c.byUID[creatorUID] == nil {
		writeError(w, http.StatusNotFound, "UP 主未配置")
		return
	}
	for uid := range groups {
		entry := c.byUID[uid]
		if entry == nil {
			continue
		}
		if entry.Status == "running" || entry.Status == "paused" || entry.Status == "queued" {
			writeError(w, http.StatusConflict, fmt.Sprintf("UID %s 有未完成的同步任务，请在同步结束后导入", uid))
			return
		}
	}
	next, ids, err := c.planImportedCollectionsLocked(data, mode)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	imported := 0
	for _, uid := range slices.Sorted(maps.Keys(groups)) {
		items := groups[uid]
		entry := c.byUID[uid]
		if entry == nil {
			entry, err = c.addCreatorLocked(a.queue.db, uid, "")
			if err != nil {
				log.Printf("import creator %s: %v", uid, err)
				writeError(w, http.StatusInternalServerError, fmt.Sprintf("已导入 %d 条，添加 UP 主 UID %s 失败", imported, uid))
				return
			}
		}
		merged := make(map[string]video, len(entry.videos)+len(items))
		for _, item := range entry.videos {
			merged[item.BVID] = item
		}
		for bvid, item := range items {
			merged[bvid] = item
		}
		videos := make([]video, 0, len(merged))
		for _, item := range merged {
			videos = append(videos, item)
		}
		sort.Slice(videos, func(i, j int) bool {
			if videos[i].PublishedAt == videos[j].PublishedAt {
				return videos[i].BVID < videos[j].BVID
			}
			return videos[i].PublishedAt > videos[j].PublishedAt
		})
		saved := snapshot{SyncedAt: time.Now().UTC(), Videos: videos}
		if err := c.save(entry.UID, saved); err != nil {
			log.Printf("import videos for UID %s: %v", entry.UID, err)
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("已导入 %d 条，保存 UID %s 的投稿失败", imported, entry.UID))
			return
		}
		entry.Error, entry.Fetched, entry.Total = "", 0, nil
		entry.apply(saved)
		imported += len(items)
	}
	if next != nil {
		if err := c.saveLinksLocked(a.queue.db, next, ids, data.collections); err != nil {
			log.Printf("import video merge links: %v", err)
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("已导入 %d 条视频，合并关系保存失败", imported))
			return
		}
	}
	if len(data.matches) != 0 {
		if err := a.saveImportedGameMatches(data.matches, data.hasProductIDs); err != nil {
			log.Printf("import game matches: %v", err)
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("已导入 %d 条视频，游戏识别结果保存失败", imported))
			return
		}
	}
	if len(data.notes) > 0 {
		if err := a.saveVideoNotes(data.notes, mode == "compatible"); err != nil {
			writeError(w, 500, "视频已导入，备注保存失败")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"imported": imported})
}

type videoCSVImport struct {
	notes         map[videoKey]string
	hasProductIDs bool
	hasStatus     bool
	videos        map[string]map[string]video
	links         map[videoKey]videoKey
	collections   map[videoKey]collectionUpdate
	matches       map[videoKey]storedGameMatch
}

func (c *catalog) planImportedCollectionsLocked(data *videoCSVImport, mode string) (map[videoKey]videoKey, map[videoKey]int64, error) {
	links, updates := data.links, data.collections
	if !data.hasStatus || (mode != "overwrite" && len(links) == 0 && len(updates) == 0) || len(data.videos) == 0 {
		return nil, nil, nil
	}
	included := func(key videoKey) bool {
		_, ok := data.videos[key.UID][key.BVID]
		return ok
	}
	next := maps.Clone(c.links)
	if mode == "overwrite" {
		for source := range next {
			if included(source) {
				delete(next, source)
			}
		}
	}
	if mode == "compatible" {
		for source, target := range links {
			if c.links[source] != (videoKey{}) || c.collections[source] != 0 || c.links[target] != (videoKey{}) {
				delete(links, source)
			}
		}
	}
	importTargets := map[videoKey]bool{}
	for _, target := range links {
		importTargets[target] = true
	}
	for main := range updates {
		if mode == "compatible" && (c.links[main] != (videoKey{}) || c.collections[main] != 0 || (!included(main) && !importTargets[main])) ||
			mode == "overwrite" && !included(main) && c.collections[main] != 0 {
			delete(updates, main)
			continue
		}
		if !included(main) && !c.hasVideoLocked(main) {
			return nil, nil, fmt.Errorf("找不到主视频 %s，请一起导入主视频", main.BVID)
		}
		if mode == "" || included(main) {
			delete(next, main)
		}
	}
	for source, target := range links {
		if !included(target) && !c.hasVideoLocked(target) {
			return nil, nil, fmt.Errorf("找不到主视频 %s，请一起导入主视频", target.BVID)
		}
		next[source] = target
	}
	if err := flattenLinks(next); err != nil {
		return nil, nil, err
	}
	if mode == "overwrite" {
		for source, previous := range c.links {
			if !included(source) && next[source] != previous {
				return nil, nil, fmt.Errorf("覆盖会改动 CSV 导入范围外的视频 %s，请将其一并导入", source.BVID)
			}
		}
	}
	ids := c.collectionIDsLocked(next)
	if mode == "overwrite" {
		hasMembers := map[videoKey]bool{}
		for _, main := range next {
			hasMembers[main] = true
		}
		for main := range ids {
			if _, grouped := updates[main]; included(main) && !grouped && !hasMembers[main] {
				delete(ids, main)
			}
		}
	}
	for main := range updates {
		if _, merged := next[main]; merged {
			return nil, nil, errors.New("集合主视频不能同时作为其他集合的成员")
		}
		id := ids[main]
		if prior := c.links[main]; id == 0 && next[prior] == main {
			id = c.collections[prior]
		}
		ids[main] = id
	}
	return next, ids, nil
}

func readVideoCSV(body io.Reader, creatorUID string, readGroups bool) (*videoCSVImport, error) {
	input := bufio.NewReader(body)
	if prefix, _ := input.Peek(3); string(prefix) == "\uFEFF" {
		_, _ = input.Discard(3)
	}
	reader := csv.NewReader(input)
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("无法读取 CSV 表头: %w", err)
	}
	withCollectionNotes := slices.Equal(header, videoCSVColumns)
	withNotes := withCollectionNotes || slices.Equal(header, notedVideoCSVColumns)
	withMarks := withNotes || slices.Equal(header, markedVideoCSVColumns)
	withProducts := withMarks || slices.Equal(header, productVideoCSVColumns)
	withGames := withProducts || slices.Equal(header, legacyGameCSVColumns)
	withCollections := withGames || slices.Equal(header, collectionVideoCSVColumns)
	withStatus := withCollections || slices.Equal(header, linkVideoCSVColumns)
	if !withStatus && !slices.Equal(header, baseVideoCSVColumns) {
		return nil, errors.New("CSV 表头不匹配，请使用本系统导出的视频数据表")
	}
	groups := map[string]map[string]video{}
	links := map[videoKey]videoKey{}
	collections := map[videoKey]collectionUpdate{}
	notes := map[videoKey]string{}
	mainByID := map[int64]videoKey{}
	matches := map[videoKey]storedGameMatch{}
	for row := 2; ; row++ {
		cells, err := reader.Read()
		if err == io.EOF {
			return &videoCSVImport{hasProductIDs: withProducts, hasStatus: withStatus && readGroups,
				notes: notes, videos: groups, links: links, collections: collections, matches: matches}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("无法读取第 %d 条 CSV 记录: %w", row, err)
		}
		uid, bvid := strings.TrimSpace(cells[0]), strings.TrimSpace(originalCSVText(cells[1]))
		if creatorUID != "" && uid != creatorUID {
			continue
		}
		created, err := strconv.ParseInt(cells[7], 10, 64)
		if !validCreatorUID(uid) || bvid == "" || err != nil || slices.ContainsFunc(cells, func(value string) bool { return !utf8.ValidString(value) }) {
			return nil, fmt.Errorf("第 %d 条 CSV 记录的 UID、BV 号、时间戳或文本编码无效", row)
		}
		if groups[uid] == nil {
			groups[uid] = map[string]video{}
		}
		groups[uid][bvid] = video{
			BVID: bvid, Title: originalCSVText(cells[2]), Description: originalCSVText(cells[3]),
			Cover: originalCSVText(cells[4]), Author: originalCSVText(cells[5]),
			Duration: originalCSVText(cells[6]), PublishedAt: created,
		}
		source := videoKey{uid, bvid}
		if withNotes {
			notes[source] = originalCSVText(cells[len(notedVideoCSVColumns)-1])
		}
		if withGames {
			match, err := readCSVGameMatch(groups[uid][bvid].Title, cells[13:])
			if err != nil {
				return nil, fmt.Errorf("第 %d 条 CSV 记录: %w", row, err)
			}
			if match == nil {
				delete(matches, source)
			} else {
				matches[source] = *match
			}
		}
		if withStatus && readGroups {
			target := videoKey{strings.TrimSpace(cells[9]), strings.TrimSpace(originalCSVText(cells[10]))}
			switch cells[8] {
			case "merged":
				if target.UID == "" || target.BVID == "" {
					return nil, fmt.Errorf("第 %d 条 CSV 记录缺少主视频 UID 或 BV 号", row)
				}
				links[source] = target
			case "":
				delete(links, source)
				target = source
			default:
				return nil, fmt.Errorf("第 %d 条 CSV 记录的视频状态无效", row)
			}
			if !withCollections {
				continue
			}
			if cells[11] == "" && cells[12] == "" && cells[8] == "" {
				continue
			}
			id, err := strconv.ParseInt(cells[11], 10, 64)
			if err != nil || id <= 0 || id >= 1<<53 {
				return nil, fmt.Errorf("第 %d 条 CSV 记录的集合 ID 无效", row)
			}
			update := collectionUpdate{id: id, title: originalCSVText(cells[12])}
			if withCollectionNotes {
				update.hasNote = true
				update.note = originalCSVText(cells[len(videoCSVColumns)-1])
			}
			if withMarks && (cells[25] != "" || cells[26] != "") {
				watched, err := strconv.ParseBool(cells[25])
				if err != nil || !validInterest(cells[26]) {
					return nil, fmt.Errorf("第 %d 条 CSV 记录的合集标记无效", row)
				}
				update.hasMarks = true
				update.marks = collectionMarks{Watched: watched, Interest: cells[26]}
			}
			if utf8.RuneCountInString(update.title) > 200 {
				return nil, fmt.Errorf("第 %d 条 CSV 记录的集合标题超过 200 个字符", row)
			}
			if existing, ok := collections[target]; ok && existing != update {
				return nil, fmt.Errorf("第 %d 条 CSV 记录和同一集合的 ID、标题、标记或备注不一致", row)
			}
			if main, ok := mainByID[id]; ok && main != target {
				return nil, fmt.Errorf("第 %d 条 CSV 记录的集合 ID 指向了不同主视频", row)
			}
			collections[target], mainByID[id] = update, target
		}
	}
}

func readCSVGameMatch(title string, cells []string) (*storedGameMatch, error) {
	name, searchTitle, model := originalCSVText(cells[1]), originalCSVText(cells[2]), originalCSVText(cells[3])
	keys := platformSearchKeys{
		ITAD: originalCSVText(cells[4]), Steam: originalCSVText(cells[5]),
		PlayStation: originalCSVText(cells[6]), Nintendo: originalCSVText(cells[7]),
	}
	var ids platformIDs
	if len(cells) >= 12 {
		ids = platformIDs{ITAD: cells[8], Steam: cells[9], PlayStation: cells[10], Nintendo: cells[11]}
		if err := ids.validate(); err != nil {
			return nil, err
		}
	}
	switch cells[0] {
	case "identified":
		if strings.TrimSpace(name) != "" {
			return &storedGameMatch{Title: title, gameMatch: gameMatch{Game: &name, SearchTitle: searchTitle, Model: model, PlatformKeys: keys, ProductIDs: ids}}, nil
		}
	case "unknown":
		if name == "" && searchTitle == "" && keys == (platformSearchKeys{}) && ids == (platformIDs{}) {
			return &storedGameMatch{Title: title, gameMatch: gameMatch{Model: model}}, nil
		}
	case "":
		if name == "" && searchTitle == "" && model == "" && keys == (platformSearchKeys{}) && ids == (platformIDs{}) {
			return nil, nil
		}
	}
	return nil, errors.New("游戏识别状态与游戏名或平台参数不一致")
}

func originalCSVText(value string) string {
	if text, escaped := strings.CutPrefix(value, "'"); escaped && csvText(text) == value {
		return text
	}
	return value
}
