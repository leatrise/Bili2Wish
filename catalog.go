package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type snapshot struct {
	SyncedAt time.Time `json:"syncedAt"`
	Videos   []video   `json:"videos"`
}

type creator struct {
	UID      string     `json:"uid"`
	Label    string     `json:"label"`
	Status   string     `json:"status"`
	Count    int        `json:"count"`
	Fetched  int        `json:"fetched"`
	Total    int        `json:"total"`
	SyncedAt *time.Time `json:"syncedAt,omitempty"`
	Error    string     `json:"error,omitempty"`
	videos   []video
}

type catalog struct {
	mu       sync.RWMutex
	creators []*creator
	byUID    map[string]*creator
	dir      string
	active   string
}

var errSyncInProgress = errors.New("已有 UP 主正在同步，请等本次同步结束")

func openCatalog(dir, configured string) (*catalog, error) {
	c := &catalog{dir: dir, creators: []*creator{}, byUID: map[string]*creator{}}
	for _, entry := range strings.Split(configured, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		uid, label, _ := strings.Cut(entry, ":")
		uid, label = strings.TrimSpace(uid), strings.TrimSpace(label)
		id, err := strconv.ParseUint(uid, 10, 64)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != uid {
			return nil, fmt.Errorf("BILI_CREATORS 包含无效 UID %q", uid)
		}
		if c.byUID[uid] != nil {
			return nil, fmt.Errorf("BILI_CREATORS 重复配置了 UID %s", uid)
		}
		entry := &creator{UID: uid, Label: label, Status: "idle", videos: []video{}}
		data, err := os.ReadFile(c.snapshotPath(uid))
		if err == nil {
			var saved snapshot
			if err := json.Unmarshal(data, &saved); err != nil || saved.SyncedAt.IsZero() {
				return nil, fmt.Errorf("无法读取 UID %s 的投稿快照", uid)
			}
			entry.apply(saved)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		c.creators = append(c.creators, entry)
		c.byUID[uid] = entry
	}
	return c, nil
}

func (c *creator) apply(saved snapshot) {
	c.Status = "ready"
	c.SyncedAt = &saved.SyncedAt
	c.videos = saved.Videos
	c.Count = len(saved.Videos)
}

func (c *catalog) snapshotPath(uid string) string {
	return filepath.Join(c.dir, uid+".json")
}

func (c *catalog) save(uid string, saved snapshot) error {
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(c.dir, ".catalog-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encodeErr := json.NewEncoder(file).Encode(saved)
	closeErr := file.Close()
	if err := errors.Join(encodeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), c.snapshotPath(uid))
}

func (c *catalog) startSync(uid string, bili bilibiliClient) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.byUID[uid]
	if entry == nil {
		return os.ErrNotExist
	}
	if c.active != "" {
		return errSyncInProgress
	}
	c.active = uid
	entry.Status, entry.Error, entry.Fetched, entry.Total = "running", "", 0, 0
	go c.sync(entry, bili)
	return nil
}

func (c *catalog) sync(entry *creator, bili bilibiliClient) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	videos, err := bili.videos(ctx, entry.UID, func(fetched, total int) {
		c.mu.Lock()
		entry.Fetched, entry.Total = fetched, total
		c.mu.Unlock()
	})
	saved := snapshot{SyncedAt: time.Now().UTC(), Videos: videos}
	if err == nil {
		if saveErr := c.save(entry.UID, saved); saveErr != nil {
			err = fmt.Errorf("保存投稿快照失败: %w", saveErr)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = ""
	if err != nil {
		entry.Status, entry.Error = "error", err.Error()
		return
	}
	entry.apply(saved)
}

func (c *catalog) status() []creator {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]creator, 0, len(c.creators))
	for _, entry := range c.creators {
		result = append(result, *entry)
	}
	return result
}

func (c *catalog) videos(uid string) ([]video, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry := c.byUID[uid]
	if entry == nil {
		return nil, false
	}
	// Snapshots are replaced as a whole. Their slices stay immutable after publication.
	return entry.videos, true
}
