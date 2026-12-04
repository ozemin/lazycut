package video

import (
	"fmt"
	"time"
)

// Truncated whole microseconds: a rounded-up seek lands past the frame and ffmpeg skips it.
func micros(d time.Duration) string {
	return fmt.Sprintf("%dus", d.Microseconds())
}
