package video

import (
	"bytes"
	"testing"
	"time"
)

type fakeTime struct{ t time.Time }

func (f *fakeTime) now() time.Time          { return f.t }
func (f *fakeTime) advance(d time.Duration) { f.t = f.t.Add(d) }

func TestAudioClockFollowsPlayedAudio(t *testing.T) {
	ft := &fakeTime{t: time.Unix(0, 0)}
	played := time.Duration(0)
	c := newAudioClock(5*time.Second, func() time.Duration { return played }, ft.now, func() {})

	if got := c.Now(); got != 5*time.Second {
		t.Fatalf("before any audio: %v, want 5s", got)
	}
	played = 400 * time.Millisecond
	ft.advance(400 * time.Millisecond)
	if got := c.Now(); got != 5400*time.Millisecond {
		t.Fatalf("after 400ms of audio: %v, want 5.4s", got)
	}
	played = 380 * time.Millisecond
	ft.advance(10 * time.Millisecond)
	if got := c.Now(); got != 5400*time.Millisecond {
		t.Fatalf("clock went back to %v", got)
	}
}

func TestAudioClockFallsBackToWallClockWhenAudioStalls(t *testing.T) {
	ft := &fakeTime{t: time.Unix(0, 0)}
	played := 200 * time.Millisecond
	stalls := 0
	c := newAudioClock(0, func() time.Duration { return played }, ft.now, func() { stalls++ })
	c.Now()

	ft.advance(audioStallTimeout)
	if got := c.Now(); got != 200*time.Millisecond {
		t.Fatalf("at the stall: %v, want 200ms", got)
	}
	ft.advance(300 * time.Millisecond)
	if got := c.Now(); got != 500*time.Millisecond {
		t.Fatalf("300ms after the stall: %v, want 500ms on the wall clock", got)
	}
	if stalls != 1 {
		t.Fatalf("onStall called %d times, want once", stalls)
	}
}

func TestSessionClockHoldsUntilStarted(t *testing.T) {
	c := &sessionClock{at: 3 * time.Second}
	if got := c.Now(); got != 3*time.Second {
		t.Fatalf("before start: %v, want 3s", got)
	}
	c.start(newWallClock(5 * time.Second))
	if got := c.Now(); got < 5*time.Second {
		t.Fatalf("after start: %v, want the started clock's 5s or later", got)
	}
}

func TestPCMSourcePlaysSilenceAfterTheAudioEnds(t *testing.T) {
	src := &pcmSource{r: bytes.NewReader([]byte{1, 2, 3, 4, 5, 6, 7, 8})}
	buf := make([]byte, 8)
	if n, err := src.Read(buf); n != 8 || err != nil || buf[0] != 1 {
		t.Fatalf("first read = %d, %v, %v", n, err, buf)
	}
	for range 3 {
		buf = []byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9}
		n, err := src.Read(buf)
		if err != nil {
			t.Fatalf("read after the end: %v", err)
		}
		if n != audioFrameBytes || !bytes.Equal(buf[:n], make([]byte, n)) {
			t.Fatalf("read after the end = %d bytes %v, want one silent frame", n, buf[:n])
		}
	}
	if got := src.read.Load(); got != 8+3*audioFrameBytes {
		t.Fatalf("counted %d bytes, want %d", got, 8+3*audioFrameBytes)
	}
}
