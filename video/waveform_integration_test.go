//go:build integration

package video

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func waitWaveform(t *testing.T, p *Player) ([]float32, WaveformState) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		peaks, state := p.Waveform()
		if state != WaveformLoading {
			return peaks, state
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("waveform still loading after 10s")
	return nil, WaveformLoading
}

func TestWaveformBeforeStartIsLoading(t *testing.T) {
	p := newTestPlayer(t, synthVideo)
	if _, state := p.Waveform(); state != WaveformLoading {
		t.Errorf("state = %v, want WaveformLoading", state)
	}
}

func TestWaveformReadyForVideoWithAudio(t *testing.T) {
	p := newTestPlayer(t, synthVideo)
	p.StartWaveform()

	peaks, state := waitWaveform(t, p)
	if state != WaveformReady {
		t.Fatalf("state = %v, want WaveformReady", state)
	}
	if len(peaks) != waveformBuckets {
		t.Fatalf("len(peaks) = %d, want %d", len(peaks), waveformBuckets)
	}
	// A steady sine should be loud across the whole timeline, not just in one spot.
	for _, i := range []int{waveformBuckets / 10, waveformBuckets / 2, waveformBuckets * 9 / 10} {
		if peaks[i] < 0.5 {
			t.Errorf("peaks[%d] = %v, want >= 0.5", i, peaks[i])
		}
	}
}

func TestWaveformUnavailableWithoutAudio(t *testing.T) {
	path := filepath.Join(t.TempDir(), "silent.mp4")
	out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "testsrc2=size=320x180:rate=30", "-t", "2",
		"-c:v", "libx264", "-preset", "ultrafast", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}

	p := newTestPlayer(t, path)
	p.StartWaveform()

	if _, state := waitWaveform(t, p); state != WaveformUnavailable {
		t.Errorf("state = %v, want WaveformUnavailable", state)
	}
}

func TestCloseStopsWaveformDecode(t *testing.T) {
	p := newTestPlayer(t, synthVideo)
	p.StartWaveform()
	p.Close()

	deadline := time.Now().Add(3 * time.Second)
	for len(childProcs(t, "ffmpeg")) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("waveform ffmpeg still running after Close")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
