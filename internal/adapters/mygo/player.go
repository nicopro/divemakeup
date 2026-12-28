// Package mygoadapter wraps upstream github.com/egoist/mygo desktop runtime services
// (streaming audio playback, read-only microphone capture, OS secrets, and permissions)
// behind clean, narrow interfaces so Dive Makeup's core remains 100% Zero-MyGo.
package mygoadapter

import (
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/audio"

	"github.com/web-casa/divemakeup/internal/engine/tutor"
	"github.com/web-casa/divemakeup/internal/media"
)

// Compile-time check ensuring StreamingPlayer directly satisfies pure-Go tutor.AudioSink (Codex P1-16).
var _ tutor.AudioSink = (*StreamingPlayer)(nil)

const (
	// Adaptive streaming playback cushion for targetRate > 1.0 on 1.0x-paced live streams:
	// absorbs ~440ms network jitter gaps without mixer underruns while running at full
	// target speed whenever enough audio is buffered or FinishTurn has arrived.
	tempoPrebuffer = 300 * time.Millisecond
	tempoLowWater  = 500 * time.Millisecond
	tempoHighWater = 900 * time.Millisecond
	tempoTickEvery = 40 * time.Millisecond
)

// StreamingPlayer coordinates a pure-Go epoch-fenced media.StreamingPCMDecoder with
// MyGo's streaming audio.Player using LatencyInteractive (~40ms mixer tail) and a
// race-free PrepareStop -> Stop -> SetPosition(0) interruption handshake.
type StreamingPlayer struct {
	mu                sync.Mutex
	dec               *media.StreamingPCMDecoder
	player            *audio.Player
	clock             *media.PlaybackClock
	ref               *media.PlaybackReference
	offEnd            func()
	finishedEpoch     uint64
	pendingFrameBytes int
	targetRate        float64
	turnQueuedFrames  int64
	turnEnded         bool
	paceStop          chan struct{}
	closed            bool
}

// NewStreamingPlayer creates an interactive-latency streaming PCM16LE player bound to initialEpoch (>0)
// with an integrated media.PlaybackClock audible time model.
func NewStreamingPlayer(sampleRate, channels int, maxDuration time.Duration, initialEpoch uint64) (*StreamingPlayer, error) {
	dec, err := media.NewStreamingPCMDecoder(sampleRate, channels, maxDuration, initialEpoch)
	if err != nil {
		return nil, err
	}
	// Interactive latency (~40ms) minimizes audible tail on barge-in/Stop compared to 250ms playback mode.
	audio.SetLatency(audio.LatencyInteractive)
	player := audio.NewPlayer(dec)
	player.SetPrimary(true)
	clk := media.NewPlaybackClock(initialEpoch, media.DefaultMixerLatency, media.DefaultEchoTailSuppression, time.Now)
	ref := media.NewPlaybackReference(time.Now)
	dec.SetPlaybackReference(ref)
	sp := &StreamingPlayer{
		dec:        dec,
		player:     player,
		clock:      clk,
		ref:        ref,
		targetRate: 1.0,
	}
	sp.offEnd = player.OnEnd(func() {
		sp.mu.Lock()
		if !sp.closed {
			st := sp.dec.Stats()
			// Verify the player actually stopped and drained all buffered frames for finishedEpoch
			// so a delayed OnEnd from an older turn can never prematurely end a newer playing turn.
			if st.TurnEnded && st.Epoch == sp.finishedEpoch && st.BufferedFrames == 0 && !sp.player.Playing() {
				sp.clock.OnNaturalEnd(sp.finishedEpoch)
			}
		}
		sp.mu.Unlock()
	})
	return sp, nil
}

// BeginTurn prepares StreamingPlayer for a fresh consecutive speech reply within the same active
// epoch after an earlier FinishTurn so turn 2..N play seamlessly without ErrTurnEnded (Codex P1-05).
func (p *StreamingPlayer) BeginTurn(epoch uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return media.ErrDecoderClosed
	}
	st := p.dec.Stats()
	if st.Epoch == epoch && !st.TurnEnded && st.BufferedFrames == 0 && !p.player.Playing() && p.turnQueuedFrames == 0 {
		return nil
	}
	if err := p.dec.BeginTurn(epoch, true); err != nil {
		return err
	}
	p.stopPaceLoopLocked()
	p.pendingFrameBytes = 0
	p.turnQueuedFrames = 0
	p.turnEnded = false
	p.player.Stop()
	p.applyTargetRateLocked()
	return nil
}

// SetPlaybackRate configures pitch-preserving playback tempo via MyGo's native WSOLA stretcher
// (clamped to [0.25, 4.0]; <=0/NaN/Inf resets to 1.0). For rates > 1.0 on live streams,
// StreamingPlayer eases smoothly toward 1.0x if unplayed buffer dips below tempoLowWater so
// 1.0x-paced providers never underrun or skip syllables.
func (p *StreamingPlayer) SetPlaybackRate(rate float64) {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		rate = 1.0
	}
	if rate < 0.25 {
		rate = 0.25
	} else if rate > 4.0 {
		rate = 4.0
	}
	p.mu.Lock()
	if !p.closed {
		p.targetRate = rate
		p.applyTargetRateLocked()
		if p.targetRate <= 1.0 || p.turnEnded {
			p.stopPaceLoopLocked()
		} else if p.player.Playing() {
			p.ensurePaceLoopLocked()
		}
	}
	p.mu.Unlock()
}

// PushPCM16 appends signed 16-bit little-endian PCM bytes for epoch and starts playback if paused.
func (p *StreamingPlayer) PushPCM16(epoch uint64, pcm16 []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return media.ErrDecoderClosed
	}
	if err := p.dec.PushPCM16(epoch, pcm16); err != nil {
		return err
	}
	if len(pcm16) > 0 {
		frameSize := 2 * p.dec.Channels()
		totalBytes := p.pendingFrameBytes + len(pcm16)
		frames := totalBytes / frameSize
		p.pendingFrameBytes = totalBytes % frameSize
		if frames > 0 {
			p.turnQueuedFrames += int64(frames)
			p.applyTargetRateLocked()
			queuedFrames := frames
			if eff := p.player.Speed(); eff > 0 && math.Abs(eff-1.0) >= 0.01 {
				queuedFrames = max(1, int(math.Round(float64(frames)/eff)))
			}
			p.clock.OnAudioQueued(epoch, queuedFrames, p.dec.SampleRate())
		}
		if !p.player.Playing() && p.readyToStartLocked() {
			p.applyTargetRateLocked()
			p.player.Play()
			if p.targetRate > 1.0 && !p.turnEnded {
				p.ensurePaceLoopLocked()
			}
		}
	}
	return nil
}

// FinishTurn marks natural end-of-utterance for epoch so OnEnd triggers once buffered PCM drains.
func (p *StreamingPlayer) FinishTurn(epoch uint64) {
	p.mu.Lock()
	if !p.closed && epoch != 0 && epoch == p.dec.Epoch() {
		p.finishedEpoch = epoch
		p.turnEnded = true
		p.stopPaceLoopLocked()
		p.dec.FinishTurn(epoch)
		p.applyTargetRateLocked()
		// Flush short utterances (< tempoPrebuffer) that held Play() awaiting more chunks.
		if p.turnQueuedFrames > 0 && !p.player.Playing() {
			p.player.Play()
		}
	}
	p.mu.Unlock()
}

// Interrupt executes the exact verified MyGo barge-in/Stop handshake:
//  1. Read heard mixer Position() and update PlaybackClock BEFORE resetting player state;
//  2. PrepareStop(newEpoch) clears prior-epoch PCM, advances epoch, unblocks any in-flight Read(),
//     and gates new Read() calls until SetPosition(0) completes;
//  3. player.Stop() mutes the mixer immediately (5ms clickless ramp), wipes MyGo's ~1s read-ahead
//     ring, bumps MyGo's seek generation, and schedules SetPosition(0).
func (p *StreamingPlayer) Interrupt(newEpoch uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return media.ErrDecoderClosed
	}
	p.stopPaceLoopLocked()
	pos := p.player.Position()
	if err := p.dec.PrepareStop(newEpoch); err != nil {
		return err
	}
	p.pendingFrameBytes = 0
	p.turnQueuedFrames = 0
	p.turnEnded = false
	p.clock.OnStop(newEpoch, pos)
	p.player.Stop()
	p.applyTargetRateLocked()
	return nil
}

func (p *StreamingPlayer) unplayedDurationLocked() time.Duration {
	sr := p.dec.SampleRate()
	if sr <= 0 || p.turnQueuedFrames <= 0 {
		return 0
	}
	queued := time.Duration(p.turnQueuedFrames * int64(time.Second) / int64(sr))
	pos := p.player.Position()
	if pos >= queued {
		return 0
	}
	return queued - pos
}

func (p *StreamingPlayer) readyToStartLocked() bool {
	if p.targetRate <= 1.0 || p.turnEnded {
		return true
	}
	return p.unplayedDurationLocked() >= tempoPrebuffer
}

func (p *StreamingPlayer) applyTargetRateLocked() {
	rate := effectiveStreamingRate(p.targetRate, p.unplayedDurationLocked(), p.turnEnded)
	stretch := math.Abs(p.targetRate-1.0) >= 0.01
	if p.player.PreservesPitch() != stretch {
		p.player.SetPreservesPitch(stretch)
	}
	if math.Abs(p.player.Speed()-rate) >= 0.01 {
		p.player.SetSpeed(rate)
	}
}

func (p *StreamingPlayer) ensurePaceLoopLocked() {
	if p.paceStop != nil || p.closed {
		return
	}
	stopCh := make(chan struct{})
	p.paceStop = stopCh
	go func() {
		tk := time.NewTicker(tempoTickEvery)
		defer tk.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-tk.C:
				p.mu.Lock()
				if p.closed || p.paceStop != stopCh || p.turnEnded || p.targetRate <= 1.0 || !p.player.Playing() {
					if p.paceStop == stopCh {
						close(stopCh)
						p.paceStop = nil
					}
					p.mu.Unlock()
					return
				}
				p.applyTargetRateLocked()
				p.mu.Unlock()
			}
		}
	}()
}

func (p *StreamingPlayer) stopPaceLoopLocked() {
	if p.paceStop != nil {
		close(p.paceStop)
		p.paceStop = nil
	}
}

// effectiveStreamingRate computes the smooth pitch-preserving playback rate given targetRate,
// currently buffered unplayed audio duration, and whether the turn has finished arriving.
func effectiveStreamingRate(targetRate float64, unplayed time.Duration, turnEnded bool) float64 {
	if targetRate <= 1.0 || turnEnded {
		return targetRate
	}
	if unplayed <= tempoLowWater {
		return 1.0
	}
	if unplayed >= tempoHighWater {
		return targetRate
	}
	frac := float64(unplayed-tempoLowWater) / float64(tempoHighWater-tempoLowWater)
	return 1.0 + frac*(targetRate-1.0)
}

// Clock returns the audible output timeline shared with EchoGate and StopCoordinator.
func (p *StreamingPlayer) Clock() *media.PlaybackClock {
	return p.clock
}

// PlaybackReference returns the decoder-read-driven 16kHz playback reference shared with EchoGate.
func (p *StreamingPlayer) PlaybackReference() *media.PlaybackReference {
	return p.ref
}

// PlayedDuration implements tutor.AudioSink, reporting the live heard playback duration prior to Interrupt().
func (p *StreamingPlayer) PlayedDuration() time.Duration {
	return p.Position()
}

// LastPlayedBeforeStop returns the heard duration captured prior to the latest Interrupt().
func (p *StreamingPlayer) LastPlayedBeforeStop() time.Duration {
	return p.clock.LastPlayedBeforeStop()
}

// PlayChime synthesizes and plays a short original UI audio cue on an independent voice
// while folding its duration into PlaybackClock's echo-suppression window.
func (p *StreamingPlayer) PlayChime(kind media.ChimeKind) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return media.ErrDecoderClosed
	}
	rate := p.dec.SampleRate()
	p.mu.Unlock()

	samples, dur, err := media.SynthesizeChimeFloat32(kind, rate)
	if err != nil {
		return err
	}
	p.clock.OnChimePlayed(dur)
	if p.ref != nil {
		p.ref.FeedChimeFloat32(samples, rate, time.Now())
	}
	audio.NewSound(rate, 1, samples).Play()
	return nil
}

// PlayCueFloat32 plays an immutable mono float32 UI earcon cue on an independent voice
// while folding its duration and samples into PlaybackClock and PlaybackReference so
// hands-free echo suppression always accounts for the cue. Callers must not mutate samples
// after calling PlayCueFloat32.
func (p *StreamingPlayer) PlayCueFloat32(samples []float32, sampleRate int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return media.ErrDecoderClosed
	}
	if sampleRate < 8000 || sampleRate > 192000 || len(samples) == 0 || len(samples) > sampleRate*5 {
		return media.ErrInvalidAudioConfig
	}
	dur := time.Duration(int64(len(samples)) * int64(time.Second) / int64(sampleRate))
	if p.clock != nil {
		p.clock.OnChimePlayed(dur)
	}
	if p.ref != nil {
		p.ref.FeedChimeFloat32(samples, sampleRate, time.Now())
	}
	audio.NewSound(sampleRate, 1, samples).Play()
	return nil
}

// Playing reports whether the underlying MyGo player is currently active.
func (p *StreamingPlayer) Playing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	return p.player.Playing()
}

// Position reports the heard playback position tracked by MyGo's mixer.
func (p *StreamingPlayer) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0
	}
	return p.player.Position()
}

// Stats returns non-PII buffer and epoch metrics from the underlying decoder.
func (p *StreamingPlayer) Stats() media.DecoderStats {
	return p.dec.Stats()
}

// OnEnd registers a callback fired when a turn finishes naturally after FinishTurn.
func (p *StreamingPlayer) OnEnd(fn func()) func() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return func() {}
	}
	return p.player.OnEnd(fn)
}

// Err reports any non-EOF decoder error observed by the MyGo stream.
func (p *StreamingPlayer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	return p.player.Err()
}

// OutputRate returns the active OS audio output sample rate (or 0 when closed).
func OutputRate() int {
	return audio.OutputRate()
}

// OutputErr returns the last OS audio output initialization error (nil when real hardware opened).
func OutputErr() error {
	return audio.Err()
}

// Close permanently shuts down the decoder FIRST (unblocking any waiting decode goroutine)
// and then closes the MyGo player so zero background goroutines leak.
func (p *StreamingPlayer) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.stopPaceLoopLocked()
	if p.offEnd != nil {
		p.offEnd()
	}
	_ = p.dec.Close()
	if p.ref != nil {
		p.ref.Clear()
	}
	p.player.Close()
	p.mu.Unlock()
	return nil
}
