package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
)

type gameMatch struct {
	Game         *string            `json:"game"`
	SearchTitle  string             `json:"searchTitle,omitempty"`
	Model        string             `json:"model"`
	PlatformKeys platformSearchKeys `json:"platformKeys"`
	ProductIDs   platformIDs        `json:"productIds"`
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

// Legacy search terms remain available for CSV round trips. Only ProductIDs build links.
type platformIDs platformSearchKeys

var slugPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
var steamPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
var psPattern = regexp.MustCompile(`^[A-Z]{2}[0-9]{4}-[A-Z0-9]{9}_[0-9]{2}-[A-Z0-9]{16}$`)

func (p platformIDs) validate() error {
	for _, field := range []struct {
		name, value string
		pattern     *regexp.Regexp
	}{
		{"itad_slug", p.ITAD, slugPattern}, {"steam_appid", p.Steam, steamPattern},
		{"playstation_product_id", p.PlayStation, psPattern}, {"nintendo_slug", p.Nintendo, slugPattern},
	} {
		if field.value != "" && !field.pattern.MatchString(field.value) {
			return errors.New(field.name + " 商品标识格式无效")
		}
	}
	return nil
}

type storedPlatformData struct {
	platformSearchKeys
	ProductIDs platformIDs `json:"productIds"`
}

func (m *gameMatch) readPlatformKeys(raw string) error {
	var data storedPlatformData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return err
	}
	m.PlatformKeys, m.ProductIDs = data.platformSearchKeys, data.ProductIDs
	return nil
}

func (m gameMatch) platformData() ([]byte, error) {
	return json.Marshal(storedPlatformData{m.PlatformKeys, m.ProductIDs})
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
	a.catalog.mu.Lock()
	defer a.catalog.mu.Unlock()
	if video, found := a.catalog.findVideoLocked(key); !found || video.Title != title {
		return nil
	}
	prior, err := a.videoGameMatch(key, title)
	if err != nil {
		return err
	}
	if prior != nil && prior.Game != nil && match.Game != nil && *prior.Game == *match.Game {
		match.PlatformKeys = prior.PlatformKeys
		if prior.ProductIDs.ITAD != "" {
			match.ProductIDs.ITAD = prior.ProductIDs.ITAD
		}
		if prior.ProductIDs.Steam != "" {
			match.ProductIDs.Steam = prior.ProductIDs.Steam
		}
		if prior.ProductIDs.PlayStation != "" {
			match.ProductIDs.PlayStation = prior.ProductIDs.PlayStation
		}
		if prior.ProductIDs.Nintendo != "" {
			match.ProductIDs.Nintendo = prior.ProductIDs.Nintendo
		}
	}
	keys, err := match.platformData()
	if err != nil {
		return err
	}
	_, err = a.queue.db.Exec(upsertGameMatch,
		key.UID, key.BVID, title, match.Game, match.SearchTitle, match.Model, string(keys))
	return err
}

func (a app) gameMatchesForExport(uid string) (map[videoKey]storedGameMatch, error) {
	query := "SELECT uid, bvid, title, game, search_title, model, platform_keys FROM video_game_matches"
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

func (a app) saveImportedGameMatches(matches map[videoKey]storedGameMatch, hasProductIDs bool) error {
	tx, err := a.queue.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, match := range matches {
		if !hasProductIDs && match.Game != nil {
			var raw string
			err := tx.QueryRow("SELECT platform_keys FROM video_game_matches WHERE uid=? AND bvid=? AND title=? AND game=?", key.UID, key.BVID, match.Title, *match.Game).Scan(&raw)
			if err == nil {
				var prior storedPlatformData
				if err := json.Unmarshal([]byte(raw), &prior); err != nil {
					return err
				}
				match.ProductIDs = prior.ProductIDs
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		keys, err := match.platformData()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(upsertGameMatch, key.UID, key.BVID, match.Title, match.Game, match.SearchTitle, match.Model, string(keys)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
