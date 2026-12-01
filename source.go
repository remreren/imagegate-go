package main

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// SourceScheme is the URL scheme imgproxy uses to read originals through our stores.
const SourceScheme = "src"

// SourceURL builds src://<storage>/<key> with the key left raw: imgproxy escapes
// %, ? and # in non-HTTP source URLs itself before parsing them.
func SourceURL(storage, key string) string {
	return SourceScheme + "://" + storage + "/" + key
}

// SourceTransport serves src:// requests from the named stores.
type SourceTransport struct {
	Stores map[string]Store
}

func (t *SourceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	store, ok := t.Stores[req.URL.Host]
	if !ok {
		return t.response(req, http.StatusNotFound, nil), nil
	}
	obj, err := store.Get(req.Context(), strings.TrimPrefix(req.URL.Path, "/"))
	if errors.Is(err, ErrNotFound) {
		return t.response(req, http.StatusNotFound, nil), nil
	}
	if err != nil {
		return t.response(req, http.StatusBadGateway, nil), nil
	}
	resp := t.response(req, http.StatusOK, obj.Body)
	resp.ContentLength = obj.Size
	resp.Header.Set("Content-Length", strconv.FormatInt(obj.Size, 10))
	resp.Header.Set("Content-Type", obj.ContentType)
	return resp, nil
}

func (t *SourceTransport) response(req *http.Request, status int, body io.ReadCloser) *http.Response {
	if body == nil {
		body = http.NoBody
	}
	return &http.Response{
		Status:     strconv.Itoa(status) + " " + http.StatusText(status),
		StatusCode: status,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{},
		Body:       body,
		Request:    req,
	}
}
