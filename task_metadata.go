package main

import "time"

// Empty fields mean that the legacy record or anonymous session has no known author/date.
type TaskMetadata struct {
	AuthorID   string     `json:"AuthorID,omitempty"`
	AuthorName string     `json:"AuthorName,omitempty"`
	CreatedAt  *time.Time `json:"CreatedAt,omitempty"`
	UpdatedAt  *time.Time `json:"UpdatedAt,omitempty"`
}
