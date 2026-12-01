package main

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// ErrNotFound is returned by Store.Get when the key doesn't exist.
var ErrNotFound = errors.New("not found")

// Object is a stored blob.
type Object struct {
	Body        io.ReadCloser
	Size        int64
	ContentType string
}

// Store reads and writes objects by slash-separated key.
type Store interface {
	Get(ctx context.Context, key string) (*Object, error)
	Put(ctx context.Context, key string, data []byte, contentType string) error
}

// NewStore builds the store for one storage config.
func NewStore(ctx context.Context, cfg StorageConfig) (Store, error) {
	switch cfg.Type {
	case "fs":
		return newFSStore(cfg.Root)
	case "s3":
		return newS3Store(ctx, cfg)
	default:
		return nil, fmt.Errorf("unsupported storage type %q", cfg.Type)
	}
}

// NewStores builds every configured store, keyed by storage name.
func NewStores(ctx context.Context, cfgs map[string]StorageConfig) (map[string]Store, error) {
	stores := make(map[string]Store, len(cfgs))
	for name, cfg := range cfgs {
		s, err := NewStore(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("storage %q: %w", name, err)
		}
		stores[name] = s
	}
	return stores, nil
}
