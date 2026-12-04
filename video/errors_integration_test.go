//go:build integration

package video

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestToolErrorsIncludeStderr(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.mp4")
	const want = "No such file or directory"

	if _, err := GetVideoProperties(missing); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("GetVideoProperties error = %v, want it to contain %q", err, want)
	}

	_, err := ExportWithProgress(context.Background(), ExportOptions{
		Input:    missing,
		Output:   filepath.Join(dir, "out.mp4"),
		OutPoint: time.Second,
	}, make(chan float64, 1000))
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("ExportWithProgress error = %v, want it to contain %q", err, want)
	}
}

func TestExportReportsProgressFromFFmpeg(t *testing.T) {
	progress := make(chan float64, 1000)
	if _, err := ExportWithProgress(context.Background(), ExportOptions{
		Input:    synthVideo,
		Output:   filepath.Join(t.TempDir(), "out.mp4"),
		OutPoint: time.Second,
	}, progress); err != nil {
		t.Fatalf("ExportWithProgress: %v", err)
	}
	// The final 1.0 is sent unconditionally; anything before it came from ffmpeg.
	if n := len(progress); n < 2 {
		t.Errorf("got %d progress updates, want ffmpeg updates before the final 1.0", n)
	}
}
