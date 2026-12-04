//go:build integration

package video

import (
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestExportConcatenatedIsFrameAccurate(t *testing.T) {
	videoOnly := filepath.Join(t.TempDir(), "noaudio.mp4")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "testsrc2=size=640x360:rate=30", "-t", "10",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "30", videoOnly).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}

	// In points sit between the source's 1 s keyframes.
	sections := []Section{
		{In: 500 * time.Millisecond, Out: 2500 * time.Millisecond},
		{In: 3300 * time.Millisecond, Out: 5300 * time.Millisecond},
		{In: 6700 * time.Millisecond, Out: 8700 * time.Millisecond},
	}

	tests := []struct {
		name         string
		input        string
		aspect       AspectRatio
		wantAudio    bool
		wantW, wantH int
	}{
		{"with audio", synthVideo, AspectOriginal, true, 640, 360},
		{"video only", videoOnly, AspectOriginal, false, 640, 360},
		{"cropped", synthVideo, Aspect1x1, true, 360, 360},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			progress := make(chan float64, 1000)
			out, err := ExportConcatenated(MultiExportOptions{
				Input:       tc.input,
				Output:      filepath.Join(t.TempDir(), "out.mp4"),
				Sections:    sections,
				AspectRatio: tc.aspect,
				Width:       640,
				Height:      360,
			}, progress)
			if err != nil {
				t.Fatalf("ExportConcatenated: %v", err)
			}

			if got := ffprobeValue(t, out, "v", "stream=nb_read_packets", "-count_packets"); got != "180" {
				t.Errorf("video frames = %s, want 180", got)
			}
			dur, _ := strconv.ParseFloat(ffprobeValue(t, out, "", "format=duration"), 64)
			if math.Abs(dur-6.0) > 0.05 {
				t.Errorf("duration = %.3fs, want 6.000s", dur)
			}
			if got := ffprobeValue(t, out, "v", "stream=width,height"); got != strconv.Itoa(tc.wantW)+","+strconv.Itoa(tc.wantH) {
				t.Errorf("size = %s, want %dx%d", got, tc.wantW, tc.wantH)
			}
			if hasAudio := ffprobeValue(t, out, "a", "stream=codec_type") != ""; hasAudio != tc.wantAudio {
				t.Errorf("has audio = %v, want %v", hasAudio, tc.wantAudio)
			}
		})
	}
}

func ffprobeValue(t *testing.T, path, stream, entries string, extra ...string) string {
	t.Helper()
	args := []string{"-v", "error"}
	if stream != "" {
		args = append(args, "-select_streams", stream)
	}
	args = append(args, extra...)
	args = append(args, "-show_entries", entries, "-of", "csv=p=0", path)
	out, err := exec.Command("ffprobe", args...).Output()
	if err != nil {
		t.Fatalf("ffprobe %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}
