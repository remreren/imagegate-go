package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/imgproxy/imgproxy/v4/fetcher/transport"
)

type errStore struct{}

func (errStore) Get(context.Context, string) (*Object, error)      { return nil, errors.New("boom") }
func (errStore) Put(context.Context, string, []byte, string) error { return errors.New("boom") }

func newSourceTransport(t *testing.T) *SourceTransport {
	t.Helper()
	s, _ := newTestFS(t)
	if err := s.Put(context.Background(), "photos/my café.png", []byte("img"), "image/png"); err != nil {
		t.Fatal(err)
	}
	return &SourceTransport{Stores: map[string]Store{"s": s, "bad": errStore{}}}
}

func roundTrip(t *testing.T, tr *SourceTransport, url string) *http.Response {
	t.Helper()
	// imgproxy escapes non-HTTP source URLs this way before building the request.
	req, err := http.NewRequest(http.MethodGet, transport.EscapeURL(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	return resp
}

func TestRoundTripOK(t *testing.T) {
	tr := newSourceTransport(t)
	resp := roundTrip(t, tr, SourceURL("s", "photos/my café.png"))
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "img" {
		t.Fatalf("status=%d body=%q", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Length") != "3" || resp.ContentLength != 3 {
		t.Errorf("Content-Length header=%q field=%d", resp.Header.Get("Content-Length"), resp.ContentLength)
	}
	if resp.Header.Get("Content-Type") != "image/png" {
		t.Errorf("Content-Type = %q", resp.Header.Get("Content-Type"))
	}
}

func TestRoundTripNotFound(t *testing.T) {
	resp := roundTrip(t, newSourceTransport(t), SourceURL("s", "nope.png"))
	if resp.StatusCode != 404 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestRoundTripUnknownStorage(t *testing.T) {
	resp := roundTrip(t, newSourceTransport(t), SourceURL("other", "x.png"))
	if resp.StatusCode != 404 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestRoundTripStoreError(t *testing.T) {
	resp := roundTrip(t, newSourceTransport(t), SourceURL("bad", "x.png"))
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}
