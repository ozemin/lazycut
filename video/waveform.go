package video

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"time"
)

const (
	waveformBuckets    = 4096
	waveformSampleRate = 8000
)

type WaveformState int

const (
	WaveformLoading WaveformState = iota
	WaveformReady
	WaveformUnavailable
)

var errNoAudio = errors.New("no audio samples")

func (p *Player) StartWaveform() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.waveformCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.waveformCancel = cancel

	go func() {
		peaks, err := loadWaveform(ctx, p.path, p.duration)
		p.mu.Lock()
		defer p.mu.Unlock()
		if err != nil {
			p.waveformState = WaveformUnavailable
			return
		}
		p.waveform = peaks
		p.waveformState = WaveformReady
	}()
}

func (p *Player) Waveform() ([]float32, WaveformState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waveform, p.waveformState
}

func loadWaveform(ctx context.Context, path string, dur time.Duration) ([]float32, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-v", "error",
		"-i", path,
		"-map", "0:a:0",
		"-ac", "1",
		"-ar", strconv.Itoa(waveformSampleRate),
		"-f", "s16le",
		"-",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	peaks, readErr := computePeaks(stdout, int(dur.Seconds()*waveformSampleRate), waveformBuckets)
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, waitErr
	}
	return peaks, nil
}

func computePeaks(r io.Reader, totalSamples, buckets int) ([]float32, error) {
	raw := make([]int32, buckets)
	buf := make([]byte, 64*1024)
	carry := 0
	n := 0
	for {
		read, err := r.Read(buf[carry:])
		avail := carry + read
		even := avail &^ 1
		for off := 0; off < even; off += 2 {
			s := int32(int16(binary.LittleEndian.Uint16(buf[off:])))
			if s < 0 {
				s = -s
			}
			b := min(n*buckets/max(totalSamples, 1), buckets-1)
			raw[b] = max(raw[b], s)
			n++
		}
		carry = copy(buf, buf[even:avail])
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if n == 0 {
		return nil, errNoAudio
	}

	var peak int32
	for _, v := range raw {
		peak = max(peak, v)
	}
	peaks := make([]float32, buckets)
	if peak == 0 {
		return peaks, nil
	}
	for i, v := range raw {
		peaks[i] = float32(v) / float32(peak)
	}
	return peaks, nil
}
