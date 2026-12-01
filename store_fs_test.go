package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func newTestFS(t *testing.T) (Store, string) {
	t.Helper()
	root := t.TempDir()
	s, err := NewStore(context.Background(), StorageConfig{Type: "fs", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func readAll(t *testing.T, o *Object) string {
	t.Helper()
	defer o.Body.Close()
	b, err := io.ReadAll(o.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFSPutGet(t *testing.T) {
	s, root := newTestFS(t)
	ctx := context.Background()
	key := "large/a b/café.png"

	if err := s.Put(ctx, key, []byte("x"), "image/png"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	o, err := s.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, o); got != "x" {
		t.Errorf("body = %q", got)
	}
	if o.ContentType != "image/png" || o.Size != 1 {
		t.Errorf("ContentType=%q Size=%d", o.ContentType, o.Size)
	}
	if _, err := os.Stat(filepath.Join(root, "large", "a b", "café.png")); err != nil {
		t.Errorf("file not at readable path: %v", err)
	}
}

func TestFSGetMissing(t *testing.T) {
	s, _ := newTestFS(t)
	_, err := s.Get(context.Background(), "nope.png")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestFSRejectsEscape(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	s, err := NewStore(context.Background(), StorageConfig{Type: "fs", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.Get(ctx, "../x"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Get(../x) err = %v, want escape error", err)
	}
	if err := s.Put(ctx, "../../x", []byte("x"), "text/plain"); err == nil {
		t.Error("Put(../../x) succeeded")
	}
	if _, err := os.Stat(filepath.Join(parent, "x")); !os.IsNotExist(err) {
		t.Error("file created outside root")
	}
}

func TestFSContentTypeFallback(t *testing.T) {
	s, root := newTestFS(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(root, "a.png"), []byte("p"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.unknownext"), []byte("p"), 0o644); err != nil {
		t.Fatal(err)
	}
	o, err := s.Get(ctx, "a.png")
	if err != nil {
		t.Fatal(err)
	}
	o.Body.Close()
	if o.ContentType != "image/png" {
		t.Errorf("png ContentType = %q", o.ContentType)
	}
	o, err = s.Get(ctx, "a.unknownext")
	if err != nil {
		t.Fatal(err)
	}
	o.Body.Close()
	if o.ContentType != "application/octet-stream" {
		t.Errorf("unknown ContentType = %q", o.ContentType)
	}
}
