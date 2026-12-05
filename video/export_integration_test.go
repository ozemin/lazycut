//go:build integration

package video

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
			out, err := ExportConcatenated(context.Background(), MultiExportOptions{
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

func TestExportCancelRemovesPartialOutput(t *testing.T) {
	tests := []struct {
		name string
		run  func(context.Context, MultiExportOptions, chan float64) error
	}{
		{"single", func(ctx context.Context, o MultiExportOptions, p chan float64) error {
			_, err := ExportWithProgress(ctx, ExportOptions{
				Input: o.Input, Output: o.Output, OutPoint: o.Sections[0].Out,
				AspectRatio: o.AspectRatio, Width: o.Width, Height: o.Height,
			}, p)
			return err
		}},
		{"separate", func(ctx context.Context, o MultiExportOptions, p chan float64) error {
			_, err := ExportSeparate(ctx, o, p)
			return err
		}},
		{"concatenated", func(ctx context.Context, o MultiExportOptions, p chan float64) error {
			_, err := ExportConcatenated(ctx, o, p)
			return err
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			opts := MultiExportOptions{
				Input: synthVideo, Output: filepath.Join(dir, "out.mp4"),
				Sections:    []Section{{In: 0, Out: 30 * time.Second}},
				AspectRatio: Aspect1x1, Width: 640, Height: 360,
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			progress := make(chan float64, 1000)
			done := make(chan error, 1)
			go func() { done <- tc.run(ctx, opts, progress) }()

			<-progress
			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want context.Canceled", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("export did not stop after cancel")
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("partial output left behind: %v", entries)
			}
		})
	}
}

func TestStreamCopyKeepsEveryAudioAndSubtitleTrack(t *testing.T) {
	srt := filepath.Join(t.TempDir(), "sub.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:00,000 --> 00:00:04,000\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := ffmpegSynth(t, "multi.mkv",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440",
		"-f", "lavfi", "-i", "sine=frequency=880",
		"-i", srt, "-i", srt, "-t", "4",
		"-map", "0", "-map", "1", "-map", "2", "-map", "3", "-map", "4",
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-c:s", "srt")

	tests := []struct {
		output              string
		wantAudio, wantSubs int
	}{
		{"out.mkv", 2, 2},
		{"out.mp4", 1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.output, func(t *testing.T) {
			out, err := ExportWithProgress(context.Background(), ExportOptions{
				Input:    src,
				Output:   filepath.Join(t.TempDir(), tc.output),
				InPoint:  time.Second,
				OutPoint: 3 * time.Second,
			}, make(chan float64, 1000))
			if err != nil {
				t.Fatalf("ExportWithProgress: %v", err)
			}
			if got := len(strings.Fields(ffprobeValue(t, out, "a", "stream=index"))); got != tc.wantAudio {
				t.Errorf("audio tracks = %d, want %d", got, tc.wantAudio)
			}
			if got := len(strings.Fields(ffprobeValue(t, out, "s", "stream=index"))); got != tc.wantSubs {
				t.Errorf("subtitle tracks = %d, want %d", got, tc.wantSubs)
			}
		})
	}
}

func TestReencodedExportsPlayInQuickTime(t *testing.T) {
	hdr := filepath.Join(t.TempDir(), "hdr.mov")
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "2",
		"-c:v", "libx265", "-x265-params", "log-level=error", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p10le", "-tag:v", "hvc1",
		"-color_primaries", "bt2020", "-color_trc", "arib-std-b67", "-colorspace", "bt2020nc",
		"-c:a", "pcm_s16le", "-shortest", hdr).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}

	tests := []struct {
		name string
		run  func(MultiExportOptions) ([]string, error)
	}{
		{"single", func(o MultiExportOptions) ([]string, error) {
			out, err := ExportWithProgress(context.Background(), ExportOptions{
				Input: o.Input, Output: o.Output, OutPoint: o.Sections[0].Out,
				AspectRatio: o.AspectRatio, Width: o.Width, Height: o.Height,
			}, make(chan float64, 1000))
			return []string{out}, err
		}},
		{"separate", func(o MultiExportOptions) ([]string, error) {
			return ExportSeparate(context.Background(), o, make(chan float64, 1000))
		}},
		{"concatenated", func(o MultiExportOptions) ([]string, error) {
			out, err := ExportConcatenated(context.Background(), o, make(chan float64, 1000))
			return []string{out}, err
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outs, err := tc.run(MultiExportOptions{
				Input: hdr, Output: filepath.Join(t.TempDir(), "out.mov"),
				Sections:    []Section{{In: 0, Out: time.Second}},
				AspectRatio: Aspect9x16, Width: 640, Height: 360,
			})
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			for _, out := range outs {
				if got := ffprobeValue(t, out, "v", "stream=codec_name,pix_fmt"); got != "h264,yuv420p" {
					t.Errorf("video = %s, want h264,yuv420p", got)
				}
				if got := ffprobeValue(t, out, "a", "stream=codec_name"); got != "aac" {
					t.Errorf("audio = %s, want aac", got)
				}
				if got := topLevelAtoms(t, out); slices.Index(got, "moov") > slices.Index(got, "mdat") {
					t.Errorf("atoms = %v, want moov before mdat", got)
				}
			}
		})
	}
}

func topLevelAtoms(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var atoms []string
	for len(data) >= 8 {
		size := uint64(binary.BigEndian.Uint32(data))
		atoms = append(atoms, string(data[4:8]))
		if size == 1 && len(data) >= 16 {
			size = binary.BigEndian.Uint64(data[8:])
		}
		if size < 8 || size > uint64(len(data)) {
			break
		}
		data = data[size:]
	}
	return atoms
}
