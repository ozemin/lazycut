//go:build integration

package video

import (
	"bufio"
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type avSample struct {
	at  time.Duration
	pos time.Duration
}

// statsFFplay puts an ffplay wrapper first on PATH that keeps the real ffplay
// but reports its audio clock on a FIFO and plays at volume 0.
func statsFFplay(t *testing.T) string {
	t.Helper()
	real, err := exec.LookPath("ffplay")
	if err != nil {
		t.Skip("ffplay not installed")
	}
	dir := t.TempDir()
	fifo := filepath.Join(dir, "stats")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexec " + real + " \"$@\" -loglevel info -stats -volume 0 2>" + fifo + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ffplay"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return fifo
}

func splitCR(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// readAudioClock records ffplay's audio clock (media time) against wall time
// since t0. ffplay subtracts its output buffer from that clock, so it tracks
// what is audible rather than what was decoded.
func readAudioClock(fifo string, t0 time.Time) <-chan []avSample {
	out := make(chan []avSample, 1)
	go func() {
		var samples []avSample
		f, err := os.Open(fifo)
		if err != nil {
			out <- nil
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Split(splitCR)
		for sc.Scan() {
			at := time.Since(t0)
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 || fields[1] != "M-A:" {
				continue
			}
			c, err := strconv.ParseFloat(fields[0], 64)
			if err != nil || math.IsNaN(c) {
				continue
			}
			samples = append(samples, avSample{at: at, pos: time.Duration(c * float64(time.Second))})
		}
		out <- samples
	}()
	return out
}

func videoAt(video []avSample, at time.Duration) (time.Duration, bool) {
	var pos time.Duration
	found := false
	for _, v := range video {
		if v.at > at {
			break
		}
		pos, found = v.pos, true
	}
	return pos, found
}

// TestAVSyncOffset measures how far the audio is ahead of the picture
// (positive: audio first) after Play, by comparing ffplay's audio clock with
// the position of the frame on screen. ffplay's own startup puts the audio a
// few hundred ms behind; a seek that lands on the wrong keyframe puts it
// seconds off.
func TestAVSyncOffset(t *testing.T) {
	dir := t.TempDir()
	longGOP := filepath.Join(dir, "longgop.mp4")
	ts := filepath.Join(dir, "longgop.ts")
	for _, args := range [][]string{
		{"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30",
			"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "30",
			"-c:v", "libx264", "-preset", "ultrafast", "-g", "250", "-c:a", "aac", "-shortest", longGOP},
		{"-i", longGOP, "-c", "copy", "-f", "mpegts", ts},
	} {
		if out, err := exec.Command("ffmpeg", append([]string{"-y", "-v", "error"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v\n%s", err, out)
		}
	}
	cases := []struct {
		name string
		path string
	}{
		{"gop30", synthVideo},
		{"gop250", longGOP},
		{"gop250-mpegts", ts},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fifo := statsFFplay(t)
			p, err := NewPlayer(c.path, 24)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Close)
			p.SetSize(120, 30)
			start := 5 * time.Second
			p.Seek(start)
			time.Sleep(300 * time.Millisecond)

			t0 := time.Now()
			audio := readAudioClock(fifo, t0)
			if err := p.Play(); err != nil {
				t.Fatal(err)
			}
			var video []avSample
			for time.Since(t0) < 4*time.Second {
				video = append(video, avSample{at: time.Since(t0), pos: p.Position()})
				time.Sleep(2 * time.Millisecond)
			}
			p.Pause()
			a := <-audio
			if len(a) == 0 {
				t.Fatal("no audio clock samples from ffplay")
			}

			firstFrame := time.Duration(-1)
			for _, v := range video {
				if v.pos > start {
					firstFrame = v.at - p.frameInterval
					break
				}
			}
			var offsets []time.Duration
			for _, s := range a {
				v, ok := videoAt(video, s.at)
				if !ok || s.at < firstFrame+500*time.Millisecond {
					continue
				}
				offsets = append(offsets, s.pos-p.properties.StartTime-v)
			}
			if len(offsets) == 0 {
				t.Fatal("audio and picture never overlapped")
			}
			var sum time.Duration
			for _, d := range offsets {
				sum += d
			}
			mean := sum / time.Duration(len(offsets))
			t.Logf("audio starts at %v (wall %v), first frame at wall %v; audio ahead of picture by %v on average",
				(a[0].pos - p.properties.StartTime).Round(time.Millisecond), a[0].at.Round(time.Millisecond),
				firstFrame.Round(time.Millisecond), mean.Round(time.Millisecond))
			if mean.Abs() > time.Second {
				t.Errorf("audio is %v off the picture", mean.Round(time.Millisecond))
			}
		})
	}
}
