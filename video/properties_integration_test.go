//go:build integration

package video

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRotatedVideoReportsDisplaySize(t *testing.T) {
	dir := t.TempDir()
	stored := filepath.Join(dir, "stored.mp4")
	rotated := filepath.Join(dir, "rotated.mp4")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "testsrc2=size=640x360:rate=30", "-t", "1",
		"-c:v", "libx264", "-preset", "ultrafast", stored).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-display_rotation", "90", "-i", stored, "-c", "copy", rotated).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}

	props, err := GetVideoProperties(rotated)
	if err != nil {
		t.Fatalf("GetVideoProperties: %v", err)
	}
	if props.Width != 360 || props.Height != 640 {
		t.Fatalf("size = %dx%d, want 360x640", props.Width, props.Height)
	}

	out, err := ExportWithProgress(context.Background(), ExportOptions{
		Input:       rotated,
		Output:      filepath.Join(dir, "out.mp4"),
		OutPoint:    500 * time.Millisecond,
		AspectRatio: Aspect16x9,
		Width:       props.Width,
		Height:      props.Height,
	}, make(chan float64, 1000))
	if err != nil {
		t.Fatalf("ExportWithProgress: %v", err)
	}
	outProps, err := GetVideoProperties(out)
	if err != nil {
		t.Fatalf("GetVideoProperties: %v", err)
	}
	if outProps.Width != 360 || outProps.Height != 202 {
		t.Errorf("output size = %dx%d, want 360x202", outProps.Width, outProps.Height)
	}
}

func TestDurationIsTheVideoStreamsWhenAudioRunsLonger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "longaudio.mp4")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=30:duration=5",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=6",
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", path).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	props, err := GetVideoProperties(path)
	if err != nil {
		t.Fatal(err)
	}
	if props.Duration != 5*time.Second {
		t.Fatalf("duration = %v, want the video's 5s", props.Duration)
	}
}
