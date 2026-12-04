package video

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

var benchSizes = []struct{ termW, termH int }{{120, 30}, {240, 60}}

const (
	benchVideoW = 1920
	benchVideoH = 1080
	benchFPS    = 24
)

func requireTools(tb testing.TB, tools ...string) {
	tb.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			tb.Skipf("%s not installed", tool)
		}
	}
}

// benchPixels renders one testsrc2 frame so encoders and chafa see video-like content.
func benchPixels(tb testing.TB, w, h int) []byte {
	tb.Helper()
	requireTools(tb, "ffmpeg")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi",
		"-i", fmt.Sprintf("testsrc2=size=%dx%d:rate=1", w, h),
		"-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgba", "-").Output()
	if err != nil {
		tb.Fatalf("ffmpeg: %v", err)
	}
	if len(out) != w*h*rgbaChannels {
		tb.Fatalf("got %d bytes, want %d", len(out), w*h*rgbaChannels)
	}
	return out
}

// benchClip writes a 10s 1080p clip with a 2s GOP, so seeks land mid-GOP like real footage.
func benchClip(tb testing.TB) string {
	tb.Helper()
	requireTools(tb, "ffmpeg", "ffprobe")
	path := filepath.Join(tb.TempDir(), "bench.mp4")
	out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%dx%d:rate=30", benchVideoW, benchVideoH),
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "10", "-c:v", "libx264", "-preset", "ultrafast", "-g", "60",
		"-pix_fmt", "yuv420p", "-c:a", "aac", path).CombinedOutput()
	if err != nil {
		tb.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return path
}

func sizeName(termW, termH int) string {
	return fmt.Sprintf("term%dx%d", termW, termH)
}

func BenchmarkEncodeFrame(b *testing.B) {
	for _, s := range benchSizes {
		pixW, pixH := computePixelDimensions(s.termW, s.termH, benchVideoW, benchVideoH)
		pixels := benchPixels(b, pixW, pixH)
		b.Run(sizeName(s.termW, s.termH), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(pixels)))
			for b.Loop() {
				if _, err := encodeFrame(pixels, pixW, pixH); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRenderChafa is the per-frame cost during playback: PNG encode, chafa spawn, and chafa itself.
func BenchmarkRenderChafa(b *testing.B) {
	requireTools(b, "chafa")
	chafaProbesTerminal()
	for _, s := range benchSizes {
		pixW, pixH := computePixelDimensions(s.termW, s.termH, benchVideoW, benchVideoH)
		pixels := benchPixels(b, pixW, pixH)
		b.Run(sizeName(s.termW, s.termH), func(b *testing.B) {
			b.ReportAllocs()
			var n int
			for b.Loop() {
				out, err := renderChafa(context.Background(), pixels, pixW, pixH, s.termW, s.termH)
				if err != nil {
					b.Fatal(err)
				}
				n = len(out)
			}
			b.ReportMetric(float64(n), "ansi-bytes/frame")
		})
	}
}

// BenchmarkFrameStream is steady-state ffmpeg decode+scale throughput per preview frame.
func BenchmarkFrameStream(b *testing.B) {
	clip := benchClip(b)
	for _, s := range benchSizes {
		b.Run(sizeName(s.termW, s.termH), func(b *testing.B) {
			b.ReportAllocs()
			var stream *FrameStream
			defer func() {
				if stream != nil {
					stream.Close()
				}
			}()
			for b.Loop() {
				if stream == nil {
					b.StopTimer()
					var err error
					stream, err = NewFrameStream(context.Background(), clip, 0, s.termW, s.termH, benchFPS, benchVideoW, benchVideoH)
					if err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				}
				_, err := stream.NextFrame()
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					stream.Close()
					stream = nil
					continue
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkSeekFrame is the latency from a seek to a rendered still: ffmpeg spawn, seek, decode, encode, chafa.
func BenchmarkSeekFrame(b *testing.B) {
	requireTools(b, "chafa")
	chafaProbesTerminal()
	clip := benchClip(b)
	p, err := NewPlayer(clip, benchFPS)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(p.Close)
	positions := []time.Duration{
		0,
		1900 * time.Millisecond,
		4500 * time.Millisecond,
		8900 * time.Millisecond,
	}
	for _, s := range benchSizes {
		b.Run(sizeName(s.termW, s.termH), func(b *testing.B) {
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				if _, err := p.renderFrame(context.Background(), positions[i%len(positions)], s.termW, s.termH); err != nil {
					b.Fatal(err)
				}
				i++
			}
		})
	}
}

func BenchmarkComputePeaks(b *testing.B) {
	const seconds = 60
	samples := seconds * waveformSampleRate
	pcm := make([]byte, samples*2)
	for i := range samples {
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(int16(i*7919)))
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(pcm)))
	for b.Loop() {
		if _, err := computePeaks(bytes.NewReader(pcm), samples, waveformBuckets); err != nil {
			b.Fatal(err)
		}
	}
}
