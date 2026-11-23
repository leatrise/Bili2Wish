package main

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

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
	active  *creator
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

	c.mu.Lock()
	q.dispatchLocked()
	c.mu.Unlock()
	return q, nil
}

func (q *syncQueue) restore() error {
	if _, err := q.db.Exec(`
		CREATE TABLE IF NOT EXISTS sync_queue_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			paused INTEGER NOT NULL CHECK (paused IN (0, 1))
		);
		INSERT OR IGNORE INTO sync_queue_settings (id, paused) VALUES (1, 0);
		CREATE TABLE IF NOT EXISTS sync_queue_jobs (
			id INTEGER PRIMARY KEY,
			uid TEXT NOT NULL UNIQUE
		);
	`); err != nil {
		return err
	}
	if err := q.db.QueryRow("SELECT paused FROM sync_queue_settings WHERE id = 1").Scan(&q.paused); err != nil {
		return err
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

func (q *syncQueue) status() queueStatus {
	q.catalog.mu.RLock()
	defer q.catalog.mu.RUnlock()
	return q.statusLocked()
}

func (q *syncQueue) statusLocked() queueStatus {
	return queueStatus{Paused: q.paused, Pending: len(q.pending), Running: q.active != nil}
}

func (q *syncQueue) setPaused(paused bool) (queueStatus, error) {
	q.catalog.mu.Lock()
	defer q.catalog.mu.Unlock()
	if _, err := q.db.Exec("UPDATE sync_queue_settings SET paused = ? WHERE id = 1", paused); err != nil {
		return queueStatus{}, err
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
	if entry.Status == "queued" || entry.Status == "running" {
		return "", errSyncInProgress
	}
	if _, err := q.db.Exec("INSERT OR REPLACE INTO sync_queue_jobs (uid) VALUES (?)", uid); err != nil {
		return "", err
	}
	entry.Status, entry.Error, entry.Fetched, entry.Total = "queued", "", 0, 0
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
	q.active = entry
	entry.Status = "running"
	go q.run(entry)
}

func (q *syncQueue) run(entry *creator) {
	saved, err := q.catalog.sync(entry, q.bili)
	q.catalog.mu.Lock()
	defer q.catalog.mu.Unlock()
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
