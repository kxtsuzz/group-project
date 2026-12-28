package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Only application documents are imported. Credentials and uploaded bytes stay outside.
var workspaceKey = regexp.MustCompile(`^data/(teams\.json|(?:users/[a-f0-9]{64}/)?(?:profile\.json|projects\.json|board(?:-[0-9]+)?\.json(?:\.board-[0-9]+\.json)?(?:\.(?:columns|archived-columns|column-order|archived|boards|description)\.json)?))$`)

func importWorkspace(ctx context.Context, db *sql.DB, root string, dry bool) (int, error) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	if e = createWorkspaceTables(ctx, tx); e != nil {
		return 0, e
	}
	count := 0
	dirs := map[string]bool{"data/": true}
	e = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("unexpected link in workspace")
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		key := "data/" + filepath.ToSlash(rel)
		if !workspaceKey.MatchString(key) {
			if strings.HasSuffix(key, ".json") && key != "data/github.json" && key != "data/yandex.json" {
				return fmt.Errorf("unrecognized document: %s", key)
			}
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil || !json.Valid(raw) {
			return fmt.Errorf("invalid document: %s", key)
		}
		var same bool
		if err = tx.QueryRowContext(ctx, "INSERT INTO taskcloud_workspace_documents VALUES($1,$2::jsonb) RETURNING body=$2::jsonb", key, string(raw)).Scan(&same); err != nil || !same {
			return fmt.Errorf("import failed: %s", key)
		}
		dirs[key[:strings.LastIndex(key, "/")+1]] = true
		count++
		return nil
	})
	if e != nil {
		return 0, e
	}
	if count == 0 {
		return 0, errors.New("no workspace documents found")
	}
	// Run only during standalone migration, before any HTTP handlers start.
	previous := work
	work = &workspaceStore{tx: tx}
	defer func() { work = previous }()
	if _, err := readTeams(); err != nil {
		return 0, err
	}
	for dir := range dirs {
		if _, err := readWorkspace(dir, "import"); err != nil {
			return 0, err
		}
	}
	if dry {
		return count, tx.Rollback()
	}
	return count, tx.Commit()
}

func createWorkspaceTables(ctx context.Context, tx *sql.Tx) error {
	_, e := tx.ExecContext(ctx, `CREATE TABLE taskcloud_workspace_version(singleton boolean PRIMARY KEY CHECK(singleton),revision bigint NOT NULL);
 INSERT INTO taskcloud_workspace_version VALUES(true,1);
 CREATE TABLE taskcloud_workspace_documents(key text PRIMARY KEY, body jsonb NOT NULL)`)
	if e != nil {
		return errors.New("cannot create workspace tables; check permissions or existing migration")
	}
	return nil
}
func initEmptyWorkspace(ctx context.Context, db *sql.DB) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = createWorkspaceTables(ctx, tx); e != nil {
		return e
	}
	return tx.Commit()
}
