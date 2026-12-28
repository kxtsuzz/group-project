package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"kanban/internal/authclients"

	"kanban/internal/authkeys"
	"kanban/internal/authprofile"
	"kanban/internal/authsessions"
	"kanban/internal/authstate"
	"kanban/internal/authusers"
)

func run(ctx context.Context) error {
	issuer, profilesEnabled := os.LookupEnv("TASKCLOUD_AUTH_ISSUER")
	if profilesEnabled && !authsessions.ValidIssuer(issuer) {
		return errors.New("TASKCLOUD_AUTH_ISSUER must be a trusted HTTPS origin without a path")
	}
	dsn := os.Getenv("TASKCLOUD_AUTH_DATABASE_URL")
	if dsn == "" {
		return errors.New("set TASKCLOUD_AUTH_DATABASE_URL to a dedicated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(2)
	store := authkeys.Store{DB: db}
	initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = store.Initialize(initCtx)
	if err == nil {
		err = (authclients.Store{DB: db}).Initialize(initCtx)
	}
	if err == nil {
		err = (authusers.Store{DB: db}).Initialize(initCtx)
	}
	if err == nil {
		err = (authsessions.Store{DB: db}).Initialize(initCtx)
	}
	cancel()
	if err != nil {
		// Driver errors may contain connection details. Never log the DSN or key material.
		return errors.New("authorization storage could not be initialized; check database connectivity, schema permissions and signing key state")
	}

	if len(os.Args) == 2 && os.Args[1] == "--init-db" {
		return nil
	}
	mux := http.NewServeMux()
	var devices *authstate.DeviceStore
	if raw, enabled := os.LookupEnv("TASKCLOUD_DEVICE_REDIS_URL"); enabled {
		if !profilesEnabled {
			return errors.New("device issuance requires TASKCLOUD_AUTH_ISSUER")
		}
		opt, e := redis.ParseURL(raw)
		if e != nil {
			return errors.New("invalid dedicated device Redis configuration")
		}
		rs := redis.NewClient(opt)
		defer rs.Close()
		devices = &authstate.DeviceStore{Redis: rs}
		mux.Handle("/oauth2/device/confirm", authstate.NewConfirmHandler(issuer, store, authusers.Store{DB: db}, authstate.DeviceStore{Redis: rs}))
		mux.Handle("/oauth2/device/authorize", authstate.NewDeviceAuthorization(issuer, authclients.Store{DB: db}, authstate.DeviceStore{Redis: rs}))
	}
	mux.Handle("/oauth2/jwks", authkeys.NewJWKSHandler(store))
	if profilesEnabled {
		providers, err := configuredProviders(issuer)
		if err != nil {
			return err
		}
		if len(providers) > 0 {
			if devices == nil {
				return errors.New("browser login requires TASKCLOUD_DEVICE_REDIS_URL")
			}
			flow := browserFlow{issuer, authclients.Store{DB: db}, authstate.CodeStore{Redis: devices.Redis}, providers}
			flow.register(mux)
		}
		registerDiscovery(mux, issuer, devices != nil, len(providers) > 0)
		registerTokenRoute(mux, issuer, db, devices)
		profiles := authprofile.NewHandler(issuer, store, authusers.Store{DB: db})
		mux.Handle("/users/me", profiles)
		mux.Handle("/users/me/logout", authprofile.NewLogoutHandler(issuer, store, authusers.Store{DB: db}, authsessions.Store{DB: db}))
		mux.Handle("/users/{id}", profiles)
		adminReads := authprofile.NewAdminReadHandler(issuer, store, authusers.Store{DB: db})
		adminPatch := authprofile.NewAdminPatchHandler(issuer, store, authusers.Store{DB: db})
		registerAdminRoutes(mux, adminReads, adminPatch)
		clientReads := authprofile.NewAdminClientReadHandler(issuer, store, authusers.Store{DB: db}, authclients.Store{DB: db})
		clientCreates := authprofile.NewAdminClientCreateHandler(issuer, store, authusers.Store{DB: db}, authclients.Store{DB: db})
		mux.Handle("/admin/clients", authprofile.AdminClientCollection(clientReads, clientCreates))
		clientPatch := authprofile.NewClientPatchHandler(issuer, store, authusers.Store{DB: db}, authclients.Store{DB: db})
		mux.Handle("/admin/clients/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case "GET":
				clientReads.ServeHTTP(w, r)
			case "PATCH":
				clientPatch.ServeHTTP(w, r)
			default:
				w.Header().Set("Allow", "GET, PATCH")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(405)
			}
		}))
		mux.Handle("/admin/clients/{id}/client-secret", authprofile.NewClientRotateHandler(issuer, store, authusers.Store{DB: db}, authclients.Store{DB: db}))
		mux.Handle("/admin/clients/", clientReads)
	}
	addr := os.Getenv("TASKCLOUD_AUTH_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8788"
	}
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := server.Shutdown(shutdown); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func registerAdminRoutes(mux *http.ServeMux, adminReads, adminPatch http.Handler) {
	mux.Handle("/admin/users", adminReads)
	mux.HandleFunc("/admin/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			adminReads.ServeHTTP(w, r)
		case http.MethodPatch:
			adminPatch.ServeHTTP(w, r)
		default:
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Allow", "GET, PATCH")
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}
