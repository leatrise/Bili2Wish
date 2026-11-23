package main

import (
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

type videoKey struct {
	UID  string `json:"uid"`
	BVID string `json:"bvid"`
}

type videoRow struct {
	video
	UID             string    `json:"uid"`
	CollectionSize  int       `json:"collectionSize,omitempty"`
	Status          string    `json:"status,omitempty"`
	MergedInto      *videoKey `json:"mergedInto,omitempty"`
	CollectionID    int64     `json:"collectionId,omitempty"`
	CollectionTitle string    `json:"collectionTitle,omitempty"`
}

func (c *catalog) videoLinks() map[videoKey]videoKey {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return maps.Clone(c.links)
}

func (c *catalog) findVideoLocked(key videoKey) (video, bool) {
	if entry := c.byUID[key.UID]; entry != nil {
		if i := slices.IndexFunc(entry.videos, func(item video) bool { return item.BVID == key.BVID }); i >= 0 {
			return entry.videos[i], true
		}
	}
	return video{}, false
}

func (c *catalog) hasVideoLocked(key videoKey) bool {
	_, found := c.findVideoLocked(key)
	return found
}

func (c *catalog) videoRowLocked(key videoKey, item video) videoRow {
	row := videoRow{video: item, UID: key.UID}
	if target, merged := c.links[key]; merged {
		row.Status, row.MergedInto = "merged", &target
		key = target
	}
	row.CollectionID = c.collections[key]
	row.CollectionTitle = c.collectionTitles[row.CollectionID]
	return row
}

// Flatten groups to their final main video while rejecting cycles.
func flattenLinks(links map[videoKey]videoKey) error {
	resolved := make(map[videoKey]bool, len(links))
	for source := range links {
		path := []videoKey{}
		current := source
		for target, exists := links[current]; exists; target, exists = links[current] {
			if done, seen := resolved[current]; seen {
				if !done {
					return errors.New("合并关系不能形成循环")
				}
				current = target
				break
			}
			resolved[current] = false
			path = append(path, current)
			current = target
		}
		for _, key := range path {
			links[key] = current
			resolved[key] = true
		}
	}
	return nil
}

func (a app) mergeVideos(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Sources []videoKey `json:"sources"`
		Target  videoKey   `json:"target"`
		Title   *string    `json:"title"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Sources) == 0 {
		writeError(w, http.StatusBadRequest, "请选择要合并的视频和主视频")
		return
	}
	var title string
	if input.Title != nil {
		title = strings.TrimSpace(*input.Title)
		if title == "" || utf8.RuneCountInString(title) > 200 {
			writeError(w, http.StatusBadRequest, "请输入集合标题，最多 200 个字符")
			return
		}
	}
	c := a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasVideoLocked(input.Target) {
		writeError(w, http.StatusNotFound, "找不到主视频，请检查 UID 和 BV 号")
		return
	}
	target := input.Target
	var previousMain videoKey
	if root, merged := c.links[target]; merged {
		if input.Title != nil {
			previousMain = root
		} else {
			target = root
			if !c.hasVideoLocked(target) {
				writeError(w, http.StatusNotFound, "该视频的主视频已不在目录中")
				return
			}
		}
	}
	next := make(map[videoKey]videoKey, len(c.links)+len(input.Sources))
	maps.Copy(next, c.links)
	if previousMain != (videoKey{}) {
		delete(next, target)
		next[previousMain] = target
	}
	for _, source := range input.Sources {
		if source == input.Target || source == target {
			writeError(w, http.StatusBadRequest, "主视频不能同时作为合并来源")
			return
		}
		if !c.hasVideoLocked(source) {
			writeError(w, http.StatusNotFound, "找不到要合并的视频")
			return
		}
		next[source] = target
	}
	if err := flattenLinks(next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := c.collectionIDsLocked(next)
	if previousMain != (videoKey{}) {
		ids[target] = c.collections[previousMain]
	}
	if ids[target] == 0 {
		for _, source := range input.Sources {
			if id := c.collections[source]; id != 0 {
				ids[target] = id
				break
			}
		}
	}
	var updates map[videoKey]collectionUpdate
	if input.Title != nil {
		updates = map[videoKey]collectionUpdate{target: {title: title}}
	}
	if err := c.saveLinksLocked(a.queue.db, next, ids, updates); err != nil {
		log.Printf("save merged videos: %v", err)
		writeError(w, http.StatusInternalServerError, "无法保存视频合并关系")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		MergedInto   videoKey `json:"mergedInto"`
		CollectionID int64    `json:"collectionId"`
		Title        string   `json:"title"`
		Cover        string   `json:"cover"`
	}{MergedInto: target, CollectionID: ids[target], Title: c.collectionTitles[ids[target]], Cover: c.collectionCoverLocked(target)})
}
