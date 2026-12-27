package rekordbox

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"time"
)

// UpdateOneLibraryWithRatings is UpdateOneLibraryAllKeys that also gives tracks their number of stars.
func UpdateOneLibraryWithRatings(ctx context.Context, dbPath string, cues map[uint32][]Cue, metadata map[uint32]Metadata, grids map[uint32]GridUpdate, stars map[uint32]int, dstPath string, kc *KeyCache) (UpdateTimes, error) {
	if len(stars) == 0 {
		return UpdateOneLibraryAllKeys(ctx, dbPath, cues, metadata, grids, dstPath, kc)
	}
	var tm UpdateTimes
	err := rewriteOneLibrary(ctx, dbPath, dstPath, kc, &tm, func(plainPath string) error {
		if err := applyAllOneLibraryUpdates(ctx, plainPath, cues, metadata, grids, &tm); err != nil {
			return err
		}
		return applyRatingUpdatesSQLite(ctx, plainPath, stars)
	})
	return tm, err
}

// UpdateAndWriteWithRatings is UpdateAndWrite that also gives tracks their number of stars.
func (p *PreparedOneLibrary) UpdateAndWriteWithRatings(ctx context.Context, cues map[uint32][]Cue, metadata map[uint32]Metadata, grids map[uint32]GridUpdate, stars map[uint32]int, dstPath string) (UpdateTimes, error) {
	if len(stars) == 0 {
		return p.UpdateAndWrite(ctx, cues, metadata, grids, dstPath)
	}
	if p == nil || p.plainPath == "" {
		return UpdateTimes{}, fmt.Errorf("onelibrary: prepared database is closed")
	}
	// The stars first: UpdateAndWrite encrypts the working copy as it then is.
	started := time.Now()
	if err := applyRatingUpdatesSQLite(ctx, p.plainPath, stars); err != nil {
		return UpdateTimes{}, err
	}
	edit := time.Since(started)
	tm, err := p.UpdateAndWrite(ctx, cues, metadata, grids, dstPath)
	tm.Edit += edit
	return tm, err
}

// applyRatingUpdatesSQLite sets each track's rating and marks the row as changed on a device, as the cue and grid
// writers do with their own counters: rekordbox counts the changes of a track's information in informationUpdateCount.
func applyRatingUpdatesSQLite(ctx context.Context, plainPath string, stars map[uint32]int) error {
	u := url.URL{Scheme: "file", Path: plainPath}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode=DELETE;`); err != nil {
		return fmt.Errorf("onelibrary: set journal_mode: %w", err)
	}
	table, err := findSQLiteTable(ctx, db, "content", "djmdcontent", "track")
	if err != nil {
		return fmt.Errorf("onelibrary: content table: %w", err)
	}
	cols, err := sqliteTableColumns(ctx, db, table)
	if err != nil {
		return err
	}
	idCol := firstSQLiteColumn(cols, "content_id", "id", "track_id")
	ratingCol := firstSQLiteColumn(cols, "rating")
	if idCol == "" || ratingCol == "" {
		return fmt.Errorf("onelibrary: content table has no id or rating column")
	}
	set := quoteSQLiteIdentifier(ratingCol) + "=?"
	if col := firstSQLiteColumn(cols, "hasmodified"); col != "" {
		set += ", " + quoteSQLiteIdentifier(col) + "=1"
	}
	if col := firstSQLiteColumn(cols, "informationupdatecount"); col != "" {
		q := quoteSQLiteIdentifier(col)
		set += ", " + q + "=COALESCE(" + q + ",0)+1"
	}
	ids := make([]uint32, 0, len(stars))
	for id := range stars {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		n := stars[id]
		if n < 0 || n > 5 {
			return fmt.Errorf("onelibrary: track %d: %d stars", id, n)
		}
		res, err := tx.ExecContext(ctx, `UPDATE `+quoteSQLiteIdentifier(table)+` SET `+set+` WHERE `+quoteSQLiteIdentifier(idCol)+`=?`, n, id)
		if err != nil {
			return fmt.Errorf("onelibrary: set the stars of %d: %w", id, err)
		}
		if rows, err := res.RowsAffected(); err != nil || rows != 1 {
			return fmt.Errorf("onelibrary: set the stars of %d: %d rows, %v", id, rows, err)
		}
	}
	return tx.Commit()
}
