package video

import (
	"errors"
	"testing"
	"time"

	"github.com/ebitengine/oto/v3"
)

func noAudioDevice() (*oto.Context, error) {
	return nil, errors.New("no audio device")
}

func TestRetiredSessionLeavesPositionAlone(t *testing.T) {
	p := &Player{frameInterval: time.Millisecond, audioPlayer: &AudioPlayer{context: noAudioDevice}}
	// select picks at random between the buffered frame and Done, so one try passes by luck half the time.
	for range 64 {
		s := newSession(0)
		s.frames <- bufferedFrame{frame: "stale", pos: time.Second}
		s.cancel()
		p.displayLoop(s)
	}
	if pos, frame := p.Position(), p.CurrentFrame(); pos != 0 || frame != "" {
		t.Fatalf("retired session wrote position=%v frame=%q", pos, frame)
	}
}

func TestNaturalEOFRestsOnLastShownFrame(t *testing.T) {
	last := 958 * time.Millisecond
	s := newSession(last - time.Millisecond)
	p := &Player{
		duration:      time.Second,
		position:      last - time.Millisecond,
		playing:       true,
		session:       s,
		frameInterval: time.Millisecond,
		audioPlayer:   &AudioPlayer{context: noAudioDevice},
	}
	s.frames <- bufferedFrame{frame: "last", pos: last}
	close(s.frames)
	p.displayLoop(s)

	if p.IsPlaying() {
		t.Fatal("still playing after EOF")
	}
	if pos, frame := p.Position(), p.CurrentFrame(); pos != last || frame != "last" {
		t.Fatalf("EOF left position=%v frame=%q, want %v %q", pos, frame, last, "last")
	}
}
