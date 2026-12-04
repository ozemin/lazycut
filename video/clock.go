package video

import (
	"sync"
	"time"
)

// A clock reports the media time playback has reached.
type clock interface {
	Now() time.Duration
}

type wallClock struct {
	start time.Duration
	at    time.Time
}

func newWallClock(start time.Duration) wallClock {
	return wallClock{start: start, at: time.Now()}
}

func (c wallClock) Now() time.Duration {
	return c.start + time.Since(c.at)
}

// A device that consumes nothing for this long is stalled, and the picture moves on without it.
const audioStallTimeout = time.Second

// audioClock is start plus the audio the device has taken. Once that stops advancing for
// audioStallTimeout it runs on the wall clock from where the audio got to.
type audioClock struct {
	start  time.Duration
	played func() time.Duration
	now    func() time.Time

	mu      sync.Mutex
	last    time.Duration
	moved   time.Time
	stalled bool
}

func newAudioClock(start time.Duration, played func() time.Duration, now func() time.Time) *audioClock {
	return &audioClock{start: start, played: played, now: now, moved: now()}
}

func (c *audioClock) Now() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.now()
	if c.stalled {
		return c.start + c.last + t.Sub(c.moved)
	}
	if p := c.played(); p > c.last {
		c.last, c.moved = p, t
	} else if t.Sub(c.moved) >= audioStallTimeout {
		c.stalled, c.moved = true, t
	}
	return c.start + c.last
}
