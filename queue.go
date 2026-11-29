package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type queueStatus struct {
	Paused  bool `json:"paused"`
	Pending int  `json:"pending"`
	Running bool `json:"running"`
}

type syncQueue struct {
	db      *sql.DB
	catalog *catalog
	bili    bilibiliClient
	// The catalog lock protects the worker state and the creator statuses together.
	paused  bool
	pending []*creator
	active  *syncJob
}

type syncJob struct {
	entry *creator
	run   *syncRun
}

var errSyncInProgress = errors.New("该 UP 主已在队列中或正在同步")

func openSyncQueue(c *catalog, bili bilibiliClient) (*syncQueue, error) {
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(c.dir, "queue.sqlite"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	q := &syncQueue{db: db, catalog: c, bili: bili}
	if err := q.restore(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("读取同步队列: %w", err)
	}
	if err := c.loadLinks(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("读取视频合并关系: %w", err)
	}

	if _, err := db.Exec(initializeCollectionMarks); err != nil {
		_ = db.Close()
		return nil, err
	}
	c.mu.Lock()
	q.dispatchLocked()
	c.mu.Unlock()
	return q, nil
}

func migrateGameInterests(db *sql.DB) error {
	const createTable = `CREATE TABLE IF NOT EXISTS game_interests (
		game TEXT PRIMARY KEY, interest TEXT NOT NULL CHECK(interest IN ('like','normal','dislike','owned'))
	)`
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(createTable); err != nil {
		return err
	}
	var supportsNormal bool
	if err := tx.QueryRow("SELECT instr(sql, ?) > 0 FROM sqlite_master WHERE type='table' AND name='game_interests'", "'normal'").Scan(&supportsNormal); err != nil {
		return err
	}
	if !supportsNormal {
		if _, err := tx.Exec(`ALTER TABLE game_interests RENAME TO old_game_interests;` + createTable + `;
			INSERT INTO game_interests(game,interest) SELECT game,interest FROM old_game_interests;
			DROP TABLE old_game_interests;`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (q *syncQueue) restore() error {
	if _, err := q.db.Exec(`
		CREATE TABLE IF NOT EXISTS video_notes (uid TEXT NOT NULL, bvid TEXT NOT NULL, note TEXT NOT NULL, PRIMARY KEY(uid,bvid));
        CREATE TABLE IF NOT EXISTS watched_videos (uid TEXT NOT NULL, bvid TEXT NOT NULL, PRIMARY KEY(uid,bvid));
        CREATE TABLE IF NOT EXISTS sync_queue_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			paused INTEGER NOT NULL CHECK (paused IN (0, 1))
		);
		INSERT OR IGNORE INTO sync_queue_settings (id, paused) VALUES (1, 0);
		CREATE TABLE IF NOT EXISTS sync_queue_jobs (
			id INTEGER PRIMARY KEY,
			uid TEXT NOT NULL UNIQUE
		);
		CREATE TABLE IF NOT EXISTS added_creators (
			id INTEGER PRIMARY KEY,
			uid TEXT NOT NULL UNIQUE,
			label TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS creator_names (
			uid TEXT NOT NULL PRIMARY KEY,
			name TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS video_game_matches (
			uid TEXT NOT NULL, bvid TEXT NOT NULL, title TEXT NOT NULL,
			game TEXT, search_title TEXT NOT NULL, model TEXT NOT NULL, platform_keys TEXT NOT NULL DEFAULT '{}',
			PRIMARY KEY (uid, bvid)
		);
	`); err != nil {
		return err
	}
	if err := migrateGameInterests(q.db); err != nil {
		return err
	}
	var hasPlatformKeys bool
	if err := q.db.QueryRow("SELECT EXISTS (SELECT 1 FROM pragma_table_info('video_game_matches') WHERE name = 'platform_keys')").Scan(&hasPlatformKeys); err != nil {
		return err
	}
	if !hasPlatformKeys {
		if _, err := q.db.Exec("ALTER TABLE video_game_matches ADD COLUMN platform_keys TEXT NOT NULL DEFAULT '{}'"); err != nil {
			return err
		}
	}
	if err := q.db.QueryRow("SELECT paused FROM sync_queue_settings WHERE id = 1").Scan(&q.paused); err != nil {
		return err
	}
	if err := q.catalog.restoreAddedCreators(q.db); err != nil {
		return fmt.Errorf("读取界面添加的 UP 主: %w", err)
	}
	if err := q.catalog.restoreCreatorNames(q.db); err != nil {
		return fmt.Errorf("读取 UP 主昵称: %w", err)
	}
	rows, err := q.db.Query("SELECT uid FROM sync_queue_jobs ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return err
		}
		if entry := q.catalog.byUID[uid]; entry != nil {
			entry.Status = "queued"
			q.pending = append(q.pending, entry)
		}
	}
	return rows.Err()
}

func (q *syncQueue) resolveCreatorName(ctx context.Context, entry creator) string {
	if entry.Label != "" || entry.Name != "" {
		return entry.Name
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	name, err := q.bili.creatorName(ctx, entry.UID)
	if err == nil {
		err = q.catalog.saveCreatorName(q.db, entry.UID, name)
	}
	if err != nil {
		log.Printf("resolve Bilibili creator %s name: %v", entry.UID, err)
		return ""
	}
	return name
}

func (q *syncQueue) status() queueStatus {
	q.catalog.mu.RLock()
	defer q.catalog.mu.RUnlock()
	return q.statusLocked()
}

func (q *syncQueue) statusLocked() queueStatus {
	return queueStatus{Paused: q.paused, Pending: len(q.pending), Running: q.active != nil && !q.paused}
}

func (q *syncQueue) setPaused(paused bool) (queueStatus, error) {
	q.catalog.mu.Lock()
	defer q.catalog.mu.Unlock()
	if _, err := q.db.Exec("UPDATE sync_queue_settings SET paused = ? WHERE id = 1", paused); err != nil {
		return queueStatus{}, err
	}
	if q.active != nil && paused != q.paused {
		q.active.run.setPaused(paused)
		if paused {
			q.active.entry.Status = "paused"
		} else {
			q.active.entry.Status = "running"
		}
	}
	q.paused = paused
	q.dispatchLocked()
	return q.statusLocked(), nil
}

func (q *syncQueue) enqueue(uid string) (string, error) {
	q.catalog.mu.Lock()
	defer q.catalog.mu.Unlock()
	entry := q.catalog.byUID[uid]
	if entry == nil {
		return "", os.ErrNotExist
	}
	if entry.Status == "queued" || (q.active != nil && q.active.entry == entry) {
		return "", errSyncInProgress
	}
	if _, err := q.db.Exec("INSERT OR REPLACE INTO sync_queue_jobs (uid) VALUES (?)", uid); err != nil {
		return "", err
	}
	entry.Status, entry.Error, entry.Fetched, entry.Total = "queued", "", 0, nil
	q.pending = append(q.pending, entry)
	q.dispatchLocked()
	return entry.Status, nil
}

func (q *syncQueue) dispatchLocked() {
	if q.paused || q.active != nil || len(q.pending) == 0 {
		return
	}
	entry := q.pending[0]
	q.pending[0] = nil
	q.pending = q.pending[1:]
	job := &syncJob{entry: entry, run: newSyncRun(context.Background(), 15*time.Minute)}
	q.active = job
	entry.Status = "running"
	go q.run(job)
}

func (q *syncQueue) run(job *syncJob) {
	entry := job.entry
	saved, err := q.catalog.sync(entry, q.bili, job.run)
	q.catalog.mu.Lock()
	defer q.catalog.mu.Unlock()
	job.run.close()
	if err == nil {
		entry.apply(saved)
	}
	// Retain the row during the sync so a worker interrupted by a restart can retry it.
	if _, dbErr := q.db.Exec("DELETE FROM sync_queue_jobs WHERE uid = ?", entry.UID); dbErr != nil {
		log.Printf("remove sync job: %v", dbErr)
		err = errors.Join(err, errors.New("无法更新同步队列数据库"))
	}
	if err != nil {
		entry.Status, entry.Error = "error", err.Error()
	}
	q.active = nil
	q.dispatchLocked()
}
