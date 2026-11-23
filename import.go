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
	groups, links, err := readVideoCSV(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			writeError(w, http.StatusRequestEntityTooLarge, "CSV 文件不能超过 64 MiB")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	c := a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	for uid := range groups {
		entry := c.byUID[uid]
		if entry == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("请先配置 UP 主 UID %s", uid))
			return
		}
		if entry.Status == "running" || entry.Status == "paused" || entry.Status == "queued" {
			writeError(w, http.StatusConflict, fmt.Sprintf("UID %s 有未完成的同步任务，请在同步结束后导入", uid))
			return
		}
	}
	var next map[videoKey]videoKey
	if len(links) != 0 {
		next = make(map[videoKey]videoKey, len(c.links)+len(links))
		maps.Copy(next, c.links)
		for source, target := range links {
			if _, included := groups[target.UID][target.BVID]; !included && !c.hasVideoLocked(target) {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("找不到主视频 %s，请一起导入主视频", target.BVID))
				return
			}
			next[source] = target
		}
		if err := flattenLinks(next); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	imported := 0
	for _, entry := range c.creators {
		items := groups[entry.UID]
		if len(items) == 0 {
			continue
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
		entry.Error, entry.Fetched, entry.Total = "", 0, 0
		entry.apply(saved)
		imported += len(items)
	}
	if next != nil {
		if err := c.saveLinksLocked(a.queue.db, next, c.collectionIDsLocked(next), nil); err != nil {
			log.Printf("import video merge links: %v", err)
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("已导入 %d 条视频，合并关系保存失败", imported))
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"imported": imported})
}

func readVideoCSV(body io.Reader) (map[string]map[string]video, map[videoKey]videoKey, error) {
	input := bufio.NewReader(body)
	if prefix, _ := input.Peek(3); string(prefix) == "\uFEFF" {
		_, _ = input.Discard(3)
	}
	reader := csv.NewReader(input)
	header, err := reader.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("无法读取 CSV 表头: %w", err)
	}
	withStatus := slices.Equal(header, videoCSVColumns)
	if !withStatus && !slices.Equal(header, baseVideoCSVColumns) {
		return nil, nil, errors.New("CSV 表头不匹配，请使用本系统导出的视频数据表")
	}
	groups := map[string]map[string]video{}
	links := map[videoKey]videoKey{}
	for row := 2; ; row++ {
		cells, err := reader.Read()
		if err == io.EOF {
			return groups, links, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("无法读取第 %d 条 CSV 记录: %w", row, err)
		}
		uid, bvid := strings.TrimSpace(cells[0]), strings.TrimSpace(originalCSVText(cells[1]))
		created, err := strconv.ParseInt(cells[7], 10, 64)
		if uid == "" || bvid == "" || err != nil || slices.ContainsFunc(cells, func(value string) bool { return !utf8.ValidString(value) }) {
			return nil, nil, fmt.Errorf("第 %d 条 CSV 记录的 UID、BV 号、时间戳或文本编码无效", row)
		}
		if groups[uid] == nil {
			groups[uid] = map[string]video{}
		}
		groups[uid][bvid] = video{
			BVID: bvid, Title: originalCSVText(cells[2]), Description: originalCSVText(cells[3]),
			Cover: originalCSVText(cells[4]), Author: originalCSVText(cells[5]),
			Duration: originalCSVText(cells[6]), PublishedAt: created,
		}
		if withStatus {
			source := videoKey{uid, bvid}
			target := videoKey{strings.TrimSpace(cells[9]), strings.TrimSpace(originalCSVText(cells[10]))}
			switch cells[8] {
			case "merged":
				if target.UID == "" || target.BVID == "" {
					return nil, nil, fmt.Errorf("第 %d 条 CSV 记录缺少主视频 UID 或 BV 号", row)
				}
				links[source] = target
			case "":
				delete(links, source)
			default:
				return nil, nil, fmt.Errorf("第 %d 条 CSV 记录的视频状态无效", row)
			}
		}
	}
}

func originalCSVText(value string) string {
	if text, escaped := strings.CutPrefix(value, "'"); escaped && csvText(text) == value {
		return text
	}
	return value
}
