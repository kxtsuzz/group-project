package main

import (
	"context"
	"kanban/internal/authsessions"
	"net/http"
	"time"
)

// Invalidate web sessions immediately. Revoking refresh tokens also covers other clients.
func (o *webOAuth) revokeAll(r *http.Request) {
	id := webID(r, "session_id")
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	s, e := o.session(ctx, id)
	if e != nil {
		return
	}
	if o.db.Set(ctx, "generation:"+s.UserID, randomID(), authsessions.RefreshTTL+time.Hour).Err() != nil {
		return
	}
	access, e := o.forAudience(ctx, id, s, o.issuer)
	if e != nil {
		return
	}
	req, e := http.NewRequestWithContext(ctx, "POST", o.issuer+"/users/me/logout", nil)
	if e != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+access)
	res, e := o.client.Do(req)
	if e == nil {
		res.Body.Close()
	}
}
