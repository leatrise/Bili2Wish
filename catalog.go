package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errCreatorExists = errors.New("该 UID 已添加")

type snapshot struct {
	SyncedAt time.Time `json:"syncedAt"`
	Videos   []video   `json:"videos"`
}

type creator struct {
	UID      string     `json:"uid"`
	Label    string     `json:"label"`
	Name     string     `json:"name,omitempty"`
	Status   string     `json:"status"`
	Count    int        `json:"count"`
	Fetched  int        `json:"fetched"`
	Total    *int       `json:"total"`
	SyncedAt *time.Time `json:"syncedAt,omitempty"`
	Error    string     `json:"error,omitempty"`
	videos   []video
}

type catalog struct {
	mu               sync.RWMutex
	creators         []*creator
	byUID            map[string]*creator
	dir              string
	links            map[videoKey]videoKey
	collections      map[videoKey]int64
	collectionTitles map[int64]string
}

func openCatalog(dir, configured string) (*catalog, error) {
	c := &catalog{dir: dir, creators: []*creator{}, byUID: map[string]*creator{}}
	for _, entry := range strings.Split(configured, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		uid, label, _ := strings.Cut(entry, ":")
		uid, label = strings.TrimSpace(uid), strings.TrimSpace(label)
		if !validCreatorUID(uid) {
			return nil, fmt.Errorf("BILI_CREATORS 包含无效 UID %q", uid)
		}
		if c.byUID[uid] != nil {
			return nil, fmt.Errorf("BILI_CREATORS 重复配置了 UID %s", uid)
		}
		entry, err := c.loadCreator(uid, label)
		if err != nil {
			return nil, err
		}
		c.registerCreator(entry)
	}
	return c, nil
}

func validCreatorUID(uid string) bool {
	id, err := strconv.ParseUint(uid, 10, 64)
	return err == nil && id != 0 && strconv.FormatUint(id, 10) == uid
}

func (c *catalog) loadCreator(uid, label string) (*creator, error) {
	entry := &creator{UID: uid, Label: label, Status: "idle", videos: []video{}}
	data, err := os.ReadFile(c.snapshotPath(uid))
	if errors.Is(err, os.ErrNotExist) {
		return entry, nil
	}
	if err != nil {
		return nil, err
	}
	var saved snapshot
	if err := json.Unmarshal(data, &saved); err != nil || saved.SyncedAt.IsZero() {
		return nil, fmt.Errorf("无法读取 UID %s 的投稿快照", uid)
	}
	entry.apply(saved)
	return entry, nil
}

func (c *catalog) registerCreator(entry *creator) {
	c.creators = append(c.creators, entry)
	c.byUID[entry.UID] = entry
}

func (c *catalog) restoreAddedCreators(db *sql.DB) error {
	rows, err := db.Query("SELECT uid, label FROM added_creators ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var uid, label string
		if err := rows.Scan(&uid, &label); err != nil {
			return err
		}
		if c.byUID[uid] != nil {
			continue
		}
		if !validCreatorUID(uid) {
			return fmt.Errorf("已保存的 UP 主包含无效 UID %q", uid)
		}
		entry, err := c.loadCreator(uid, label)
		if err != nil {
			return err
		}
		c.registerCreator(entry)
	}
	return rows.Err()
}

func (c *catalog) addCreator(db *sql.DB, uid, label string) (creator, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, err := c.addCreatorLocked(db, uid, label)
	if err != nil {
		return creator{}, err
	}
	return *entry, nil
}

func (c *catalog) addCreatorLocked(db *sql.DB, uid, label string) (*creator, error) {
	if c.byUID[uid] != nil {
		return nil, errCreatorExists
	}
	entry, err := c.loadCreator(uid, label)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec("INSERT INTO added_creators (uid, label) VALUES (?, ?)", uid, label); err != nil {
		return nil, err
	}
	c.registerCreator(entry)
	return entry, nil
}

func (c *catalog) restoreCreatorNames(db *sql.DB) error {
	rows, err := db.Query("SELECT uid, name FROM creator_names")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var uid, name string
		if err := rows.Scan(&uid, &name); err != nil {
			return err
		}
		if entry := c.byUID[uid]; entry != nil {
			entry.Name = name
		}
	}
	return rows.Err()
}

func (c *catalog) saveCreatorName(db *sql.DB, uid, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := db.Exec(`INSERT INTO creator_names (uid, name) VALUES (?, ?)
		ON CONFLICT(uid) DO UPDATE SET name = excluded.name`, uid, name); err != nil {
		return err
	}
	c.byUID[uid].Name = name
	return nil
}

func (c *creator) apply(saved snapshot) {
	c.Status = "ready"
	c.SyncedAt = &saved.SyncedAt
	c.videos = saved.Videos
	c.Count = len(saved.Videos)
	for _, item := range saved.Videos {
		if c.Name != "" {
			break
		}
		c.Name = strings.TrimSpace(item.Author)
	}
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

func (c *catalog) sync(entry *creator, bili bilibiliClient, run *syncRun) (snapshot, error) {
	existing, _ := c.videos(entry.UID)
	known := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		known[item.BVID] = struct{}{}
	}
	newVideos, err := bili.videos(run, entry.UID, known, func(fetched, total int) {
		c.mu.Lock()
		entry.Fetched, entry.Total = fetched, &total
		c.mu.Unlock()
	})
	if err != nil {
		return snapshot{}, err
	}
	videos := existing
	if len(existing) == 0 {
		videos = newVideos
	} else if len(newVideos) != 0 {
		videos = append(newVideos, existing...)
		sort.SliceStable(videos, func(i, j int) bool { return videos[i].PublishedAt > videos[j].PublishedAt })
	}
	saved := snapshot{SyncedAt: time.Now().UTC(), Videos: videos}
	if err := c.save(entry.UID, saved); err != nil {
		return snapshot{}, fmt.Errorf("保存投稿快照失败: %w", err)
	}
	return saved, nil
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
