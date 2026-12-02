package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCLIDispatch(t *testing.T) {
	cases := []struct {
		args     []string
		code     int
		inStdout string
		inStderr string
	}{
		{nil, 2, "", "Usage:"},
		{[]string{"version"}, 0, "imagegate dev", ""},
		{[]string{"--version"}, 0, "imagegate dev", ""},
		{[]string{"help"}, 0, "imagegate serve", ""},
		{[]string{"bogus"}, 2, "", `unknown command "bogus"`},
		{[]string{"validate", "-config", "config.example.yaml"}, 0, "pipelines: xapp, yapp, ypreview", ""},
		{[]string{"validate", "-config", "nope.yaml"}, 1, "", "nope.yaml"},
		{[]string{"serve", "extra"}, 2, "", `unexpected argument "extra"`},
		{[]string{"render", "x.png"}, 2, "", "Usage: imagegate render"},
		{[]string{"render", "-preset", "large", "-options", "rs:fit:1:1", "x.png"}, 2, "", "Usage: imagegate render"},
		{[]string{"render", "-config", "config.example.yaml", "-preset", "huge", "x.png"}, 1, "", `preset "huge" not in`},
		{[]string{"render", "x.png", "-config", "config.example.yaml", "-preset", "huge"}, 1, "", `preset "huge" not in`},
		{[]string{"render", "-options", "f:png", "a.png", "b.png"}, 2, "", "Usage: imagegate render"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var out, errb bytes.Buffer
			code := runCLI(tc.args, &out, &errb)
			if code != tc.code {
				t.Errorf("code = %d, want %d (stderr: %s)", code, tc.code, errb.String())
			}
			if !strings.Contains(out.String(), tc.inStdout) {
				t.Errorf("stdout = %q, want it to contain %q", out.String(), tc.inStdout)
			}
			if !strings.Contains(errb.String(), tc.inStderr) {
				t.Errorf("stderr = %q, want it to contain %q", errb.String(), tc.inStderr)
			}
		})
	}
}

func TestDefaultRenderOutput(t *testing.T) {
	cases := map[string]string{
		"image/webp": "/a/photo-rendered.webp",
		"image/jpeg": "/a/photo-rendered.jpg",
		"image/avif": "/a/photo-rendered.avif",
	}
	for ct, want := range cases {
		if got := defaultRenderOutput("/a/photo.jpg", "", ct); got != want {
			t.Errorf("%s: got %q, want %q", ct, got, want)
		}
	}
}
