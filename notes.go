package main

import (
	"encoding/json"
	"net/http"
)

func (a app) setVideoNote(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Note *string `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || input.Note == nil {
		writeError(w, 400, "请提供有效的视频备注")
		return
	}
	key := videoKey{r.PathValue("uid"), r.PathValue("bvid")}
	a.catalog.mu.RLock()
	defer a.catalog.mu.RUnlock()
	if !a.catalog.hasVideoLocked(key) {
		writeError(w, 404, "找不到视频")
		return
	}
	if err := a.saveVideoNotes(map[videoKey]string{key: *input.Note}, false); err != nil {
		writeError(w, 500, "无法保存备注")
		return
	}
	writeJSON(w, 200, input)
}

func (a app) saveVideoNotes(notes map[videoKey]string, preserveExisting bool) error {
	tx, err := a.queue.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insert := "INSERT INTO video_notes(uid,bvid,note) VALUES(?,?,?) ON CONFLICT(uid,bvid) DO UPDATE SET note=excluded.note"
	if preserveExisting {
		insert = "INSERT OR IGNORE INTO video_notes(uid,bvid,note) VALUES(?,?,?)"
	}
	for key, note := range notes {
		if note != "" {
			_, err = tx.Exec(insert, key.UID, key.BVID, note)
		} else if !preserveExisting {
			_, err = tx.Exec("DELETE FROM video_notes WHERE uid=? AND bvid=?", key.UID, key.BVID)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a app) videoNotesForExport(uid string) (map[videoKey]string, error) {
	query := "SELECT uid,bvid,note FROM video_notes"
	var args []any
	if uid != "" {
		query += " WHERE uid=?"
		args = append(args, uid)
	}
	rows, err := a.queue.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes := map[videoKey]string{}
	for rows.Next() {
		var key videoKey
		var note string
		if err := rows.Scan(&key.UID, &key.BVID, &note); err != nil {
			return nil, err
		}
		notes[key] = note
	}
	return notes, rows.Err()
}
