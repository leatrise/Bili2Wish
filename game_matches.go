package main

import (
	"database/sql"
	"errors"
)

type gameMatch struct {
	Game        *string `json:"game"`
	SearchTitle string  `json:"searchTitle,omitempty"`
	Model       string  `json:"model"`
}

func (a app) videoGameMatch(key videoKey, title string) (*gameMatch, error) {
	var match gameMatch
	err := a.queue.db.QueryRow(`SELECT game, search_title, model FROM video_game_matches
		WHERE uid = ? AND bvid = ? AND title = ?`, key.UID, key.BVID, title).Scan(&match.Game, &match.SearchTitle, &match.Model)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &match, err
}

func (a app) saveVideoGameMatch(key videoKey, title string, match *gameMatch) error {
	a.catalog.mu.RLock()
	defer a.catalog.mu.RUnlock()
	if video, found := a.catalog.findVideoLocked(key); !found || video.Title != title {
		return nil
	}
	_, err := a.queue.db.Exec(`INSERT INTO video_game_matches (uid, bvid, title, game, search_title, model)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (uid, bvid) DO UPDATE SET
		title = excluded.title, game = excluded.game, search_title = excluded.search_title, model = excluded.model`,
		key.UID, key.BVID, title, match.Game, match.SearchTitle, match.Model)
	return err
}
