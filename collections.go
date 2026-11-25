package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type collectionMarks struct {
	Watched  bool   `json:"watched"`
	Interest string `json:"interest"`
}

type videoCollection struct {
	collectionMarks
	Note    string            `json:"note"`
	ID      int64             `json:"id"`
	Main    videoKey          `json:"main"`
	Members []videoKey        `json:"members,omitempty"`
	Title   string            `json:"title"`
	Cover   string            `json:"cover"`
	Items   []collectionVideo `json:"items,omitempty"`
}

type collectionVideo struct {
	video
	IsMain    bool   `json:"isMain"`
	UID       string `json:"uid"`
	Available bool   `json:"available"`
}

type collectionUpdate struct {
	note     string
	hasNote  bool
	marks    collectionMarks
	hasMarks bool
	id       int64
	title    string
}

func migrateCollections(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS video_collections (
		id INTEGER PRIMARY KEY AUTOINCREMENT, main_uid TEXT NOT NULL, main_bvid TEXT NOT NULL, title TEXT NOT NULL DEFAULT '',
		UNIQUE (main_uid, main_bvid)
	);
	CREATE TABLE IF NOT EXISTS video_collection_members (
		uid TEXT NOT NULL, bvid TEXT NOT NULL, collection_id INTEGER NOT NULL REFERENCES video_collections(id),
		PRIMARY KEY (uid, bvid)
	);
	CREATE INDEX IF NOT EXISTS video_collection_members_by_collection ON video_collection_members(collection_id);`); err != nil {
		return err
	}
	var hasTitle bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM pragma_table_info('video_collections') WHERE name = 'title')").Scan(&hasTitle); err != nil {
		return err
	}
	if !hasTitle {
		if _, err := tx.Exec("ALTER TABLE video_collections ADD COLUMN title TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	var hasMarks bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('video_collections') WHERE name='watched')").Scan(&hasMarks); err != nil {
		return err
	}
	if !hasMarks {
		if _, err := tx.Exec("ALTER TABLE video_collections ADD COLUMN watched INTEGER; ALTER TABLE video_collections ADD COLUMN interest TEXT NOT NULL DEFAULT '';"); err != nil {
			return err
		}
	}
	var hasNote bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM pragma_table_info('video_collections') WHERE name = 'note')").Scan(&hasNote); err != nil {
		return err
	}
	if !hasNote {
		if _, err := tx.Exec("ALTER TABLE video_collections ADD COLUMN note TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	var legacy bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'video_merges')").Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err := tx.Exec(`INSERT INTO video_collections (main_uid, main_bvid)
			SELECT DISTINCT target_uid, target_bvid FROM video_merges;
		INSERT INTO video_collection_members (uid, bvid, collection_id)
			SELECT m.uid, m.bvid, c.id FROM video_merges m JOIN video_collections c
			ON c.main_uid = m.target_uid AND c.main_bvid = m.target_bvid;
		DROP TABLE video_merges;`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const initializeCollectionMarks = `UPDATE video_collections AS c SET
 watched=EXISTS(SELECT 1 FROM watched_videos w WHERE w.uid=c.main_uid AND w.bvid=c.main_bvid),
 interest=COALESCE((SELECT i.interest FROM video_game_matches m JOIN game_interests i ON i.game=m.game WHERE m.uid=c.main_uid AND m.bvid=c.main_bvid),'') WHERE watched IS NULL`

func (c *catalog) loadLinks(db *sql.DB) error {
	if err := migrateCollections(db); err != nil {
		return err
	}
	rows, err := db.Query(`SELECT c.id, c.main_uid, c.main_bvid, c.title, m.uid, m.bvid
		FROM video_collections c LEFT JOIN video_collection_members m ON m.collection_id = c.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	c.links = map[videoKey]videoKey{}
	c.collections = map[videoKey]int64{}
	c.collectionTitles = map[int64]string{}
	for rows.Next() {
		var id int64
		var main videoKey
		var title string
		var uid, bvid sql.NullString
		if err := rows.Scan(&id, &main.UID, &main.BVID, &title, &uid, &bvid); err != nil {
			return err
		}
		c.collections[main] = id
		c.collectionTitles[id] = title
		if uid.Valid {
			c.links[videoKey{uid.String, bvid.String}] = main
		}
	}
	return rows.Err()
}

func (c *catalog) collectionIDsLocked(next map[videoKey]videoKey) map[videoKey]int64 {
	ids := make(map[videoKey]int64, len(c.collections))
	for main, id := range c.collections {
		if _, merged := next[main]; !merged {
			ids[main] = id
		}
	}
	for _, main := range next {
		if _, exists := ids[main]; !exists {
			ids[main] = 0
		}
	}
	return ids
}

func (c *catalog) saveLinksLocked(db *sql.DB, next map[videoKey]videoKey, ids map[videoKey]int64, updates map[videoKey]collectionUpdate) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	retained := make(map[int64]bool, len(ids))
	for _, id := range ids {
		retained[id] = true
	}
	for _, id := range c.collections {
		if !retained[id] {
			if _, err := tx.Exec("DELETE FROM video_collection_members WHERE collection_id = ?", id); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM video_collections WHERE id = ?", id); err != nil {
				return err
			}
		}
	}
	if len(updates) != 0 {
		var lastID int64
		if err := tx.QueryRow("SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'video_collections'), 0)").Scan(&lastID); err != nil {
			return err
		}
		// Reserve imported IDs before issuing automatic IDs. IDs previously used here stay reserved.
		for main, update := range updates {
			if ids[main] == 0 && update.id > lastID {
				if _, err := tx.Exec("INSERT INTO video_collections (id, main_uid, main_bvid, title) VALUES (?, ?, ?, ?)", update.id, main.UID, main.BVID, update.title); err != nil {
					return err
				}
				ids[main] = update.id
				retained[update.id] = true
			}
		}
	}
	for main, id := range ids {
		if id == 0 {
			result, err := tx.Exec("INSERT INTO video_collections (main_uid, main_bvid) VALUES (?, ?)", main.UID, main.BVID)
			if err != nil {
				return err
			}
			id, err = result.LastInsertId()
			if err != nil {
				return err
			}
			ids[main] = id
		} else if c.collections[main] != id {
			if _, err := tx.Exec("UPDATE video_collections SET main_uid = ?, main_bvid = ? WHERE id = ?", main.UID, main.BVID, id); err != nil {
				return err
			}
		}
	}
	for source := range c.links {
		if _, kept := next[source]; !kept {
			if _, err := tx.Exec("DELETE FROM video_collection_members WHERE uid = ? AND bvid = ?", source.UID, source.BVID); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(initializeCollectionMarks); err != nil {
		return err
	}
	for main, update := range updates {
		if update.hasNote {
			if _, err := tx.Exec("UPDATE video_collections SET note=? WHERE id=?", update.note, ids[main]); err != nil {
				return err
			}
		}
		if update.hasMarks {
			if _, err := tx.Exec("UPDATE video_collections SET watched=?,interest=? WHERE id=?", update.marks.Watched, update.marks.Interest, ids[main]); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE video_collections SET title = ? WHERE id = ?", update.title, ids[main]); err != nil {
			return err
		}
	}
	for source, main := range next {
		id := ids[main]
		if c.collections[c.links[source]] != id {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO video_collection_members (uid, bvid, collection_id) VALUES (?, ?, ?)`,
				source.UID, source.BVID, id); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.links, c.collections = next, ids
	for id := range c.collectionTitles {
		if !retained[id] {
			delete(c.collectionTitles, id)
		}
	}
	for main, update := range updates {
		c.collectionTitles[ids[main]] = update.title
	}
	return nil
}

func (c *catalog) collectionCoverLocked(main videoKey) string {
	if entry := c.byUID[main.UID]; entry != nil {
		for _, item := range entry.videos {
			if item.BVID == main.BVID {
				return item.Cover
			}
		}
	}
	return ""
}

func (a app) getVideoCollection(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "集合 ID 无效")
		return
	}
	result, err := a.readVideoCollection(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "找不到视频集合")
		return
	}
	if err != nil {
		log.Printf("read video collection: %v", err)
		writeError(w, http.StatusInternalServerError, "无法读取视频集合")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a app) readVideoCollection(id int64) (videoCollection, error) {
	a.catalog.mu.RLock()
	defer a.catalog.mu.RUnlock()
	return a.readVideoCollectionLocked(id)
}

func (a app) readVideoCollectionLocked(id int64) (videoCollection, error) {
	db := a.queue.db
	result := videoCollection{ID: id}
	if err := db.QueryRow("SELECT main_uid, main_bvid, title, watched, interest, note FROM video_collections WHERE id = ?", id).Scan(&result.Main.UID, &result.Main.BVID, &result.Title, &result.Watched, &result.Interest, &result.Note); err != nil {
		return result, err
	}
	result.Cover = a.catalog.collectionCoverLocked(result.Main)
	rows, err := db.Query("SELECT uid, bvid FROM video_collection_members WHERE collection_id = ? ORDER BY uid, bvid", id)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var member videoKey
		if err := rows.Scan(&member.UID, &member.BVID); err != nil {
			return result, err
		}
		result.Members = append(result.Members, member)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	keys := append([]videoKey{result.Main}, result.Members...)
	positions := make(map[videoKey]int, len(keys))
	result.Items = make([]collectionVideo, len(keys))
	for i, key := range keys {
		positions[key] = i
		result.Items[i] = collectionVideo{video: video{BVID: key.BVID, Title: key.BVID}, UID: key.UID}
	}
	for _, creator := range a.catalog.creators {
		for _, item := range creator.videos {
			if i, found := positions[videoKey{creator.UID, item.BVID}]; found {
				result.Items[i] = collectionVideo{video: item, UID: creator.UID, Available: true}
			}
		}
	}
	result.Items[0].IsMain = true
	sort.Slice(result.Items, func(i, j int) bool {
		a, b := result.Items[i], result.Items[j]
		if a.PublishedAt != b.PublishedAt {
			return a.PublishedAt != 0 && (b.PublishedAt == 0 || a.PublishedAt < b.PublishedAt)
		}
		if a.UID != b.UID {
			return a.UID < b.UID
		}
		return a.BVID < b.BVID
	})
	return result, nil
}

func (a app) removeCollectionVideos(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var videos []videoKey
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err != nil || id <= 0 || json.NewDecoder(r.Body).Decode(&videos) != nil || len(videos) == 0 {
		writeError(w, http.StatusBadRequest, "请选择要移出的合集视频")
		return
	}
	c := a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	group, err := a.readVideoCollectionLocked(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "找不到视频集合")
		return
	}
	if err != nil {
		log.Printf("read collection for removal: %v", err)
		writeError(w, http.StatusInternalServerError, "无法读取合集")
		return
	}
	removed := make(map[videoKey]bool, len(videos))
	for _, key := range videos {
		if key != group.Main && c.links[key] != group.Main {
			writeError(w, http.StatusConflict, "所选视频已不在此合集中，请刷新后重试")
			return
		}
		removed[key] = true
	}
	next := maps.Clone(c.links)
	ids := maps.Clone(c.collections)
	delete(ids, group.Main)
	main := group.Main
	if removed[main] {
		main = videoKey{}
	}
	for _, item := range group.Items {
		key := videoKey{item.UID, item.BVID}
		delete(next, key)
		if removed[key] {
			continue
		}
		if main == (videoKey{}) {
			main = key
		}
		if key == main {
			ids[key] = id
		} else {
			next[key] = main
		}
	}
	if err := c.saveLinksLocked(a.queue.db, next, ids, nil); err != nil {
		log.Printf("remove collection videos: %v", err)
		writeError(w, http.StatusInternalServerError, "无法移出所选视频")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"empty": main == (videoKey{})})
}

func (a app) setVideoCollectionTitle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "集合 ID 无效")
		return
	}
	var input struct {
		Title string `json:"title"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if json.NewDecoder(r.Body).Decode(&input) != nil {
		writeError(w, http.StatusBadRequest, "请提供有效的集合标题")
		return
	}
	input.Title = strings.TrimSpace(input.Title)
	if input.Title == "" || utf8.RuneCountInString(input.Title) > 200 {
		writeError(w, http.StatusBadRequest, "请输入集合标题，最多 200 个字符")
		return
	}
	c := a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	err = a.queue.db.QueryRowContext(r.Context(), "UPDATE video_collections SET title = ? WHERE id = ? RETURNING title", input.Title, id).Scan(&input.Title)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "找不到视频集合")
		return
	}
	if err != nil {
		log.Printf("rename video collection: %v", err)
		writeError(w, http.StatusInternalServerError, "无法保存集合标题")
		return
	}
	c.collectionTitles[id] = input.Title
	writeJSON(w, http.StatusOK, input)
}

func (a app) setVideoCollectionMain(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var target videoKey
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err != nil || id <= 0 || json.NewDecoder(r.Body).Decode(&target) != nil {
		writeError(w, http.StatusBadRequest, "请提供有效的集合和主视频")
		return
	}
	c := a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.collections[target] == id {
		writeJSON(w, http.StatusOK, videoCollection{ID: id, Main: target, Title: c.collectionTitles[id], Cover: c.collectionCoverLocked(target)})
		return
	}
	previous, member := c.links[target]
	if !member || c.collections[previous] != id || !c.hasVideoLocked(target) {
		writeError(w, http.StatusBadRequest, "请从该集合已同步的成员中选择主视频")
		return
	}
	next := maps.Clone(c.links)
	for source, main := range next {
		if main == previous {
			next[source] = target
		}
	}
	delete(next, target)
	next[previous] = target
	ids := c.collectionIDsLocked(next)
	ids[target] = id
	if err := c.saveLinksLocked(a.queue.db, next, ids, nil); err != nil {
		log.Printf("change main video: %v", err)
		writeError(w, http.StatusInternalServerError, "无法保存主视频")
		return
	}
	writeJSON(w, http.StatusOK, videoCollection{ID: id, Main: target, Title: c.collectionTitles[id], Cover: c.collectionCoverLocked(target)})
}
