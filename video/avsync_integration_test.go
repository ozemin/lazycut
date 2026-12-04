//go:build integration

package video

import (
	"encoding/binary"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A beep that starts 500ms after the seek point: decoding from the keyframe
// before the seek (GOP 250, ~8s) instead of the seek itself plays it seconds late.
func TestAudioStartsAtTheSeekPosition(t *testing.T) {
	dir := t.TempDir()
	mp4 := filepath.Join(dir, "beep.mp4")
	ts := filepath.Join(dir, "beep.ts")
	for _, args := range [][]string{
		{
			"-y", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=30:duration=10",
			"-f", "lavfi", "-i", "aevalsrc=if(gte(t\\,5.5)\\,sin(2*PI*440*t)\\,0):s=48000:d=10",
			"-c:v", "libx264", "-preset", "ultrafast", "-g", "250", "-c:a", "aac", mp4,
		},
		{"-y", "-v", "error", "-i", mp4, "-c", "copy", "-f", "mpegts", ts},
	} {
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v\n%s", err, out)
		}
	}
	for _, path := range []string{mp4, ts} {
		t.Run(filepath.Ext(path), func(t *testing.T) {
			cmd := audioCommand(path, 5*time.Second)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("audio decode: %v", err)
			}
			first := -1
			for i := 0; i+4 <= len(out); i += 4 {
				if math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(out[i:])))) > 0.05 {
					first = i / audioFrameBytes
					break
				}
			}
			if first < 0 {
				t.Fatal("no beep in the decoded audio")
			}
			at := time.Duration(first) * time.Second / audioSampleRate
			if d := at - 500*time.Millisecond; d.Abs() > 30*time.Millisecond {
				t.Fatalf("beep heard %v after the seek point, want 500ms", at)
			}
		})
	}
}

// The picture on screen follows the session clock, whatever drives it.
func TestPictureFollowsTheClock(t *testing.T) {
	p := newTestPlayer(t, synthVideo)
	p.SetSize(120, 30)
	p.Seek(5 * time.Second)
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	var worst time.Duration
	for range 100 {
		p.mu.Lock()
		clk, pos := p.session.clock, p.position
		p.mu.Unlock()
		if clk.clk.Load() == nil {
			t.Fatal("clock not started 1s after Play")
		}
		worst = max(worst, (clk.Now() - pos).Abs())
		time.Sleep(20 * time.Millisecond)
	}
	p.Pause()
	t.Logf("picture at most %v off the clock", worst)
	if limit := 3 * p.frameInterval; worst > limit {
		t.Fatalf("picture %v off the clock, want at most %v", worst, limit)
	}
}

func TestUnmuteWhilePlayingRestoresSound(t *testing.T) {
	if _, err := sharedAudioContext(); err != nil {
		t.Skipf("no audio device: %v", err)
	}
	p := newTestPlayer(t, synthVideo)
	p.SetSize(120, 30)
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	p.ToggleMute()
	a := p.audioPlayer
	a.mu.Lock()
	player := a.player
	a.mu.Unlock()
	p.Pause()
	if player == nil || player.Volume() != 1 {
		t.Fatal("unmuting while playing left the sound off")
	}
}
