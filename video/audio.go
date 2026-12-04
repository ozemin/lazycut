package video

import (
	"os/exec"
	"sync"
	"time"
)

type AudioPlayer struct {
	filePath  string
	startTime time.Duration
	cmd       *exec.Cmd
	muted     bool
	mu        sync.Mutex
}

func NewAudioPlayer(filePath string, startTime time.Duration) *AudioPlayer {
	return &AudioPlayer{
		filePath:  filePath,
		startTime: startTime,
		muted:     false,
	}
}

func (a *AudioPlayer) Start(position time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.muted {
		return
	}

	a.stopLocked()

	// ffplay's -ss lands on the keyframe before position, so atrim drops the audio
	// up to it. atrim sees container timestamps, which begin at startTime.
	a.cmd = exec.Command("ffplay",
		"-nodisp",
		"-autoexit",
		"-vn",
		"-ss", micros(position),
		"-af", "atrim=start="+micros(a.startTime+position),
		"-loglevel", "quiet",
		a.filePath,
	)

	_ = a.cmd.Start()
}

func (a *AudioPlayer) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()
}

func (a *AudioPlayer) stopLocked() {
	if a.cmd != nil && a.cmd.Process != nil {
		_ = a.cmd.Process.Kill()
		_ = a.cmd.Wait()
		a.cmd = nil
	}
}

func (a *AudioPlayer) ToggleMute() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.muted = !a.muted
	if a.muted {
		a.stopLocked()
	}
}

func (a *AudioPlayer) IsMuted() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.muted
}
