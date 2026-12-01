package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	"golang.org/x/image/webp"
)

var (
	testEngine *Engine
	testOrig   Store
)

// TestMain runs one engine for the package (vips is process-global). Signing is
// on, so every successful render also proves Render signs paths correctly.
func TestMain(m *testing.M) {
	os.Exit(runEngineTests(m))
}

func runEngineTests(m *testing.M) int {
	os.Setenv("IMGPROXY_KEY", "736563726574")
	os.Setenv("IMGPROXY_SALT", "68656c6c6f")
	// A fallback image must never turn a missing original into a cacheable 200.
	os.Setenv("IMGPROXY_FALLBACK_IMAGE_DATA", base64.StdEncoding.EncodeToString(testPNG(10, 10)))

	dir, err := os.MkdirTemp("", "imagegate-engine")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	defer os.RemoveAll(dir)

	ctx := context.Background()
	testOrig, err = NewStore(ctx, StorageConfig{Type: "fs", Root: dir})
	if err != nil {
		fmt.Println(err)
		return 1
	}
	for _, k := range []string{"a/pic one.png", "a/100% #1?é.png"} {
		if err := testOrig.Put(ctx, k, testPNG(400, 300), "image/png"); err != nil {
			fmt.Println(err)
			return 1
		}
	}

	testEngine, err = NewEngine(ctx, map[string]Store{"orig": testOrig})
	if err != nil {
		fmt.Println("NewEngine:", err)
		return 1
	}
	defer testEngine.Close(ctx)
	return m.Run()
}

func testPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func TestRenderResize(t *testing.T) {
	res, err := testEngine.Render(context.Background(), "rs:fit:100:100/f:webp", SourceURL("orig", "a/pic one.png"))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.Status != 200 {
		t.Fatalf("status = %d, body = %q", res.Status, res.Body)
	}
	if res.ContentType != "image/webp" {
		t.Errorf("ContentType = %q", res.ContentType)
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(res.Body))
	if err != nil {
		t.Fatalf("decode webp: %v", err)
	}
	if cfg.Width != 100 || cfg.Height != 75 {
		t.Errorf("size = %dx%d, want 100x75", cfg.Width, cfg.Height)
	}
}

func TestRenderMissing(t *testing.T) {
	res, err := testEngine.Render(context.Background(), "rs:fit:100:100", SourceURL("orig", "a/missing.png"))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.Status != 404 {
		t.Fatalf("status = %d, want 404", res.Status)
	}
}

func TestRenderSpecialKey(t *testing.T) {
	res, err := testEngine.Render(context.Background(), "rs:fit:100:100", SourceURL("orig", "a/100% #1?é.png"))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.Status != 200 {
		t.Fatalf("status = %d, body = %q", res.Status, res.Body)
	}
}
