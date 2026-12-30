package media

import (
	"bytes"
	"errors"
	"image/jpeg"
	"os"
	"os/exec"
	"testing"
)

func TestThumbnailByteBudget(t *testing.T) {
	out := thumbOutput{limit: 4}
	if _, err := out.Write([]byte("test")); err != nil {
		t.Fatal(err)
	}
	if n, err := out.Write([]byte("x")); n != 0 || !errors.Is(err, ErrUnsupported) || out.data.String() != "test" {
		t.Fatal("output changed beyond limit")
	}
	dir := t.TempDir()
	for _, length := range []int64{-1, 0, 2, 6, (4 << 30) + 1} {
		src := bytes.NewReader([]byte("demo"))
		_, err := externalThumb(t.Context(), src, length, dir, 128, "video")
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("length %d: %v", length, err)
		}
		if length == 2 && src.Len() != 1 {
			t.Fatal("read past declared size and one-byte check")
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("temporary file left behind", err)
	}
}

// A generated local clip verifies the normal path and short-clip retry.
// No downloaded samples or network services are needed.
func TestLocalVideoPreview(t *testing.T) {
	if !HasFFmpeg() {
		t.Skip("ffmpeg required")
	}
	for _, duration := range []string{"2", "0.25"} {
		cmd := exec.CommandContext(t.Context(), "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=160x120:r=8:d="+duration, "-an", "-c:v", "mpeg4", "-f", "matroska", "pipe:1")
		data, err := cmd.Output()
		if err != nil {
			t.Fatal("creating local fixture", err)
		}
		thumb, err := Thumbnail(t.Context(), bytes.NewReader(data), int64(len(data)), "video/mp4", 128, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumb))
		if err != nil || cfg.Width != 128 || cfg.Height != 96 {
			t.Fatal("unexpected preview", cfg, err)
		}
	}
}
