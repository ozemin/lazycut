//go:build integration

package video

import (
	"context"
	"math"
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
	props, err := GetVideoProperties(longAudioVideo(t))
	if err != nil {
		t.Fatal(err)
	}
	if props.Duration != 5*time.Second {
		t.Fatalf("duration = %v, want the video's 5s", props.Duration)
	}
}

func ffmpegSynth(t *testing.T, name string, args ...string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), name)
	full := append([]string{"-y", "-v", "error"}, args...)
	if b, err := exec.Command("ffmpeg", append(full, out)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, b)
	}
	return out
}

func TestCoverArtIsNotAVideoStream(t *testing.T) {
	cover := ffmpegSynth(t, "cover.png", "-f", "lavfi", "-i", "testsrc2=size=300x300", "-frames:v", "1")
	path := ffmpegSynth(t, "song.m4a",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-i", cover, "-t", "2",
		"-map", "0", "-map", "1", "-c:a", "aac", "-c:v", "png", "-disposition:v", "attached_pic")

	props, err := GetVideoProperties(path)
	if err != nil {
		t.Fatal(err)
	}
	if props.Width != 0 || props.Height != 0 || props.FPS != 0 {
		t.Fatalf("got %dx%d @ %v fps from cover art, want no video stream", props.Width, props.Height, props.FPS)
	}
}

func TestVariableFrameRateReportsAverageFPS(t *testing.T) {
	// 60 fps for 2s, then every 6th frame (10 fps): 120 + 20 = 140 frames.
	path := ffmpegSynth(t, "vfr.mp4",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=60,select='lt(t,2)+not(mod(n,6))'", "-t", "4",
		"-fps_mode", "vfr", "-c:v", "libx264", "-preset", "ultrafast")

	props, err := GetVideoProperties(path)
	if err != nil {
		t.Fatal(err)
	}
	want := 140 / props.Duration.Seconds()
	if math.Abs(props.FPS-want) > 0.5 {
		t.Fatalf("FPS = %.2f, want the average %.2f", props.FPS, want)
	}
}
