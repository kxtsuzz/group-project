package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"kanban/internal/resourceapi"
)

type creationReceipt struct {
	RequestKey string
	Payload    string
}
type creationReceiptContext struct{}

func fingerprint(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func prepareCreation(ctx context.Context, b *Board, actor string, v resourceapi.TaskInput) (context.Context, int, error) {
	if v.IdempotencyKey == "" {
		return ctx, 0, nil
	}
	key := fingerprint([]string{actor, v.IdempotencyKey})
	v.IdempotencyKey = ""
	receipt := creationReceipt{key, fingerprint(v)}
	for _, t := range b.tasks {
		if t.CreationReceipt != nil && t.CreationReceipt.RequestKey == key {
			if t.CreationReceipt.Payload != receipt.Payload || t.Archived || !b.columnActive(t.Column) {
				return ctx, 0, resourceapi.Fault{Status: 409, Code: "conflict"}
			}
			return ctx, t.ID, nil
		}
	}
	return context.WithValue(ctx, creationReceiptContext{}, &receipt), 0, nil
}
