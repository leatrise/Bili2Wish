package main

import (
	"database/sql"
	"encoding/json"
	"errors"
)

type gameMatch struct {
	Game         *string            `json:"game"`
	SearchTitle  string             `json:"searchTitle,omitempty"`
	Model        string             `json:"model"`
	PlatformKeys platformSearchKeys `json:"platformKeys"`
}

type platformSearchKeys struct {
	ITAD        string `json:"itad"`
	Steam       string `json:"steam"`
	PlayStation string `json:"playStation"`
	Nintendo    string `json:"nintendo"`
}

type storedGameMatch struct {
	Title string
	gameMatch
}

const upsertGameMatch = `INSERT INTO video_game_matches (uid, bvid, title, game, search_title, model, platform_keys)
	VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (uid, bvid) DO UPDATE SET
	title = excluded.title, game = excluded.game, search_title = excluded.search_title, model = excluded.model,
	platform_keys = excluded.platform_keys`

func (m *gameMatch) fillDefaultPlatformKeys() {
	if m.Game != nil && m.PlatformKeys == (platformSearchKeys{}) {
		term := m.SearchTitle
		if term == "" {
			term = *m.Game
		}
		m.PlatformKeys = platformSearchKeys{ITAD: term, Steam: term, PlayStation: term, Nintendo: term}
	}
}

func (m *gameMatch) readPlatformKeys(raw string) error {
	if err := json.Unmarshal([]byte(raw), &m.PlatformKeys); err != nil {
		return err
	}
	if raw == "{}" {
		m.fillDefaultPlatformKeys()
	}
	return nil
}

func (a app) videoGameMatch(key videoKey, title string) (*gameMatch, error) {
	var match gameMatch
	var keys string
	err := a.queue.db.QueryRow(`SELECT game, search_title, model, platform_keys FROM video_game_matches
		WHERE uid = ? AND bvid = ? AND title = ?`, key.UID, key.BVID, title).Scan(&match.Game, &match.SearchTitle, &match.Model, &keys)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &match, match.readPlatformKeys(keys)
}

func (a app) saveVideoGameMatch(key videoKey, title string, match *gameMatch) error {
	a.catalog.mu.RLock()
	defer a.catalog.mu.RUnlock()
	if video, found := a.catalog.findVideoLocked(key); !found || video.Title != title {
		return nil
	}
	keys, err := json.Marshal(match.PlatformKeys)
	if err != nil {
		return err
	}
	_, err = a.queue.db.Exec(upsertGameMatch,
		key.UID, key.BVID, title, match.Game, match.SearchTitle, match.Model, string(keys))
	return err
}

func (a app) gameMatchesForExport() (map[videoKey]storedGameMatch, error) {
	rows, err := a.queue.db.Query("SELECT uid, bvid, title, game, search_title, model, platform_keys FROM video_game_matches")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := map[videoKey]storedGameMatch{}
	for rows.Next() {
		var key videoKey
		var match storedGameMatch
		var keys string
		if err := rows.Scan(&key.UID, &key.BVID, &match.Title, &match.Game, &match.SearchTitle, &match.Model, &keys); err != nil {
			return nil, err
		}
		if err := match.readPlatformKeys(keys); err != nil {
			return nil, err
		}
		matches[key] = match
	}
	return matches, rows.Err()
}

func (a app) saveImportedGameMatches(matches map[videoKey]storedGameMatch) error {
	tx, err := a.queue.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, match := range matches {
		keys, err := json.Marshal(match.PlatformKeys)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(upsertGameMatch, key.UID, key.BVID, match.Title, match.Game, match.SearchTitle, match.Model, string(keys)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
