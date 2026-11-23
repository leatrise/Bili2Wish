package main

import (
	"database/sql"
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
	Status     string    `json:"status,omitempty"`
	MergedInto *videoKey `json:"mergedInto,omitempty"`
}

func (c *catalog) loadLinks(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS video_merges (
		uid TEXT NOT NULL, bvid TEXT NOT NULL, target_uid TEXT NOT NULL, target_bvid TEXT NOT NULL,
		PRIMARY KEY (uid, bvid)
	)`); err != nil {
		return err
	}
	rows, err := db.Query("SELECT uid, bvid, target_uid, target_bvid FROM video_merges")
	if err != nil {
		return err
	}
	defer rows.Close()
	c.links = map[videoKey]videoKey{}
	for rows.Next() {
		var source, target videoKey
		if err := rows.Scan(&source.UID, &source.BVID, &target.UID, &target.BVID); err != nil {
			return err
		}
		c.links[source] = target
	}
	return rows.Err()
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

func (c *catalog) saveLinksLocked(db *sql.DB, next map[videoKey]videoKey) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for source := range c.links {
		if _, kept := next[source]; !kept {
			if _, err := tx.Exec("DELETE FROM video_merges WHERE uid = ? AND bvid = ?", source.UID, source.BVID); err != nil {
				return err
			}
		}
	}
	for source, target := range next {
		if c.links[source] != target {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO video_merges (uid, bvid, target_uid, target_bvid) VALUES (?, ?, ?, ?)`,
				source.UID, source.BVID, target.UID, target.BVID); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.links = next
	return nil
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
	if err := c.saveLinksLocked(a.queue.db, next); err != nil {
		log.Printf("save merged videos: %v", err)
		writeError(w, http.StatusInternalServerError, "无法保存视频合并关系")
		return
	}
	writeJSON(w, http.StatusOK, map[string]videoKey{"mergedInto": target})
}
