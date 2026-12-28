package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	"time"
)

func startWorkspace() *auth {
	mode := os.Getenv("TASKCLOUD_WORKSPACE")
	if mode == "" && len(os.Args) == 1 {
		if _, err := os.Stat("data/postgres.enabled"); !os.IsNotExist(err) {
			log.Fatal("PostgreSQL workspace required")
		}
		return newAuth()
	}
	if mode != "postgres" {
		log.Fatal("Set TASKCLOUD_WORKSPACE=postgres")
	}
	dsn := os.Getenv("TASKCLOUD_RESOURCE_AUTH_DSN")
	if dsn == "" {
		log.Fatal("Missing workspace database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		log.Fatal("Invalid workspace database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if len(os.Args) == 2 && os.Args[1] == "--workspace-init" {
		if e := initEmptyWorkspace(ctx, db); e != nil {
			log.Fatal(e)
		}
		log.Print("Empty workspace initialized")
		os.Exit(0)
	}
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || (os.Args[1] != "--workspace-check" && os.Args[1] != "--workspace-import") {
			log.Fatal("Unknown workspace command")
		}
		count, e := importWorkspace(ctx, db, "data", os.Args[1] == "--workspace-check")
		if e != nil {
			log.Fatal(e)
		}
		log.Printf("%s: %d documents", os.Args[1], count)
		os.Exit(0)
	}
	if os.Getenv("TASKCLOUD_WEB_REDIS_URL") == "" {
		log.Fatal("PostgreSQL workspace requires shared web sessions")
	}
	work = &workspaceStore{db: db}
	v, err := work.begin(ctx, false)
	if err != nil {
		log.Fatal("Workspace unavailable; check PostgreSQL and migration")
	}
	a := newAuth()
	work.tx.Rollback()
	work.tx = nil
	work.revision = v
	return a
}
