package main

import (
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// pipeline is one camera's capture and encoder, shared by all of its viewer sessions
// (spec section 8.3). It is opened for the first session and closed after the last one.
type pipeline struct {
	camera  discoveredCamera
	capture *VideoCapture

	mu    sync.Mutex
	sinks map[*Session]*sink
	done  chan struct{} // closed when the capture goroutine has stopped

	closing atomic.Bool
	// onFailure is called (from the capture goroutine) when capture stops by itself, for example
	// because the camera was unplugged.
	onFailure func(err error)
}

// sink is one session's bounded queue. A slow session skips to the next keyframe on its own.
type sink struct {
	queue    chan Frame
	skipping bool
}

func openPipeline(cam discoveredCamera, cfg CaptureConfig, onFailure func(error)) (*pipeline, error) {
	cfg.Device = cam.Path
	capture, err := NewVideoCapture(cfg)
	if err != nil {
		return nil, err
	}
	p := &pipeline{camera: cam, capture: capture, sinks: map[*Session]*sink{}, done: make(chan struct{}), onFailure: onFailure}
	go p.run(cfg.FPS)
	return p, nil
}

// add attaches a session; it gets its own frame queue and writer goroutine.
func (p *pipeline) add(s *Session, queueLen int) {
	q := &sink{queue: make(chan Frame, queueLen)}
	p.mu.Lock()
	p.sinks[s] = q
	p.mu.Unlock()
	go func() {
		for f := range q.queue {
			s.WriteFrame(f)
		}
	}()
}

// remove detaches a session and reports how many remain.
func (p *pipeline) remove(s *Session) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if q, ok := p.sinks[s]; ok {
		close(q.queue)
		delete(p.sinks, s)
	}
	return len(p.sinks)
}

// close stops the capture and releases the device. It can take a few seconds (the capture loop
// waits for frames with a timeout), so callers run it in the background.
func (p *pipeline) close() {
	p.closing.Store(true)
	_ = p.capture.Close()
	<-p.done
	p.mu.Lock()
	for s, q := range p.sinks {
		close(q.queue)
		delete(p.sinks, s)
	}
	p.mu.Unlock()
}

func (p *pipeline) run(fps int) {
	defer close(p.done)
	var frames, keyFrames, dropped, bytes, maxQueued int
	var maxGap time.Duration
	var lastCaptured time.Time
	lastStats := time.Now()
	err := p.capture.Run(func(f Frame) {
		frames++
		if !lastCaptured.IsZero() {
			maxGap = max(maxGap, f.Captured.Sub(lastCaptured))
		}
		lastCaptured = f.Captured
		bytes += len(f.Data)
		if f.IsKeyFrame {
			keyFrames++
		}
		p.mu.Lock()
		for _, q := range p.sinks {
			maxQueued = max(maxQueued, len(q.queue))
			if q.skipping && !f.IsKeyFrame {
				dropped++
				continue
			}
			select {
			case q.queue <- f:
				q.skipping = false
			default:
				dropped++
				q.skipping = true
				p.capture.RequestKeyFrame()
			}
		}
		sessions := len(p.sinks)
		p.mu.Unlock()
		if d := time.Since(lastStats); d >= statsInterval {
			log.Printf("camera %s: %.1f fps, %d kbps, %d keyframes, max frame gap %s, max queued %d, %d dropped (sender behind), %d sessions in last %s",
				p.camera.Path, float64(frames)/d.Seconds(), int(float64(bytes)*8/d.Seconds()/1000), keyFrames, maxGap.Round(time.Millisecond),
				maxQueued, dropped, sessions, d.Round(time.Second))
			frames, keyFrames, dropped, bytes, maxQueued, maxGap, lastStats = 0, 0, 0, 0, 0, 0, time.Now()
		}
	})
	if p.closing.Load() {
		return
	}
	log.Printf("camera %s: capture stopped: %v", p.camera.Path, err)
	if p.onFailure != nil {
		p.onFailure(err)
	}
}
