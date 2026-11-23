package main

import (
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
)

type videoKey struct {
	UID  string `json:"uid"`
	BVID string `json:"bvid"`
}

type videoRow struct {
	video
	Status       string    `json:"status,omitempty"`
	MergedInto   *videoKey `json:"mergedInto,omitempty"`
	CollectionID int64     `json:"collectionId,omitempty"`
}

func (c *catalog) videoLinks() map[videoKey]videoKey {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return maps.Clone(c.links)
}

func (c *catalog) hasVideoLocked(key videoKey) bool {
	entry := c.byUID[key.UID]
	return entry != nil && slices.ContainsFunc(entry.videos, func(item video) bool { return item.BVID == key.BVID })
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
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Sources) == 0 {
		writeError(w, http.StatusBadRequest, "请选择要合并的视频和主视频")
		return
	}
	c := a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasVideoLocked(input.Target) {
		writeError(w, http.StatusNotFound, "找不到主视频，请检查 UID 和 BV 号")
		return
	}
	target := input.Target
	if root, merged := c.links[target]; merged {
		target = root
		if !c.hasVideoLocked(target) {
			writeError(w, http.StatusNotFound, "该视频的主视频已不在目录中")
			return
		}
	}
	next := make(map[videoKey]videoKey, len(c.links)+len(input.Sources))
	maps.Copy(next, c.links)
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
	if ids[target] == 0 {
		for _, source := range input.Sources {
			if id := c.collections[source]; id != 0 {
				ids[target] = id
				break
			}
		}
	}
	if err := c.saveLinksLocked(a.queue.db, next, ids); err != nil {
		log.Printf("save merged videos: %v", err)
		writeError(w, http.StatusInternalServerError, "无法保存视频合并关系")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		MergedInto   videoKey `json:"mergedInto"`
		CollectionID int64    `json:"collectionId"`
	}{MergedInto: target, CollectionID: ids[target]})
}
