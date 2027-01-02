package nativeaudio

import (
	"context"
	"errors"
	"time"

	"uniclog.io/sonoryx/internal/audio"
)

func (d *Controller) PreviewSoundPack() error {
	pack, volume := d.pipeline.SoundPreviewSettings()
	return d.playPreview(volume,
		func(ctx context.Context) bool { return d.pipeline.PlaySoundPreviewInSession(ctx, pack) },
		func() [][]int16 { return d.pipeline.RenderSoundPreview(pack, volume) },
		100*time.Millisecond)
}

// PlayCallCue plays one short signal, independently of the settings preview.
func (d *Controller) PlayCallCue(ctx context.Context, phase string) {
	if ctx.Err() != nil || d.ctx.Err() != nil || d.pipeline == nil {
		return
	}
	d.StopSoundPreview()
	samples := d.pipeline.CallCue(phase)
	if len(samples) == 0 {
		return
	}
	d.soundPreviewRun.Lock()
	defer d.soundPreviewRun.Unlock()
	if ctx.Err() != nil || d.ctx.Err() != nil {
		return
	}
	config := audio.DefaultCodecConfig()
	player, err := NewMalgoPlayer(config, d.DeviceSelection().PlaybackID)
	if err != nil {
		d.logger.Printf("call cue: %v", err)
		return
	}
	defer player.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(d.ctx, cancel)
	defer stop()
	if err := writePreviewPCM(ctx, player, samples, config.SamplesPerFrame*config.Channels); err != nil && !errors.Is(err, context.Canceled) {
		d.logger.Printf("call cue playback: %v", err)
	}
}

// PreviewAnnouncements speaks every phrase in the selected voice and
// language, at the common sound volume.
func (d *Controller) PreviewAnnouncements() error {
	_, volume := d.pipeline.SoundPreviewSettings()
	return d.playPreview(volume, d.pipeline.PlayAnnouncementPreviewInSession,
		d.pipeline.RenderAnnouncementPreview, 800*time.Millisecond)
}

// playPreview replaces any running preview. It plays through the session
// player while connected and through a short-lived player otherwise.
func (d *Controller) playPreview(volume float32, inSession func(context.Context) bool, render func() [][]int16, pause time.Duration) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	d.soundPreviewMu.Lock()
	if d.soundPreviewCancel != nil {
		d.soundPreviewCancel()
	}
	ctx, cancel := context.WithCancel(d.ctx)
	d.soundPreviewCancel = cancel
	d.soundPreviewMu.Unlock()

	d.soundPreviewRun.Lock()
	defer d.soundPreviewRun.Unlock()
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil
	}

	if volume <= 0 {
		return nil
	}
	// The session player is already open. A second WASAPI stream on the same
	// endpoint, especially Remote Desktop audio, stalls for the whole open
	// attempt before the first sample.
	if inSession(ctx) {
		return nil
	}
	player, err := NewMalgoPlayer(audio.DefaultCodecConfig(), d.DeviceSelection().PlaybackID)
	if err != nil {
		if inSession(ctx) {
			return nil
		}
		return err
	}
	defer func() { _ = player.Close() }()

	frame := audio.DefaultCodecConfig()
	frameSamples := frame.SamplesPerFrame * frame.Channels
	if frameSamples <= 0 {
		frameSamples = 960
	}
	for _, samples := range render() {
		if err := writePreviewPCM(ctx, player, samples, frameSamples); err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
	return nil
}

func (d *Controller) StopSoundPreview() {
	d.soundPreviewMu.Lock()
	defer d.soundPreviewMu.Unlock()
	if d.soundPreviewCancel != nil {
		d.soundPreviewCancel()
	}
}

func writePreviewPCM(ctx context.Context, player audio.Player, samples []int16, frameSamples int) error {
	if len(samples) == 0 {
		return nil
	}
	written := 0
	for primed := 0; primed < 3 && written < len(samples); primed++ {
		end := written + frameSamples
		if end > len(samples) {
			end = len(samples)
		}
		if err := player.Write(samples[written:end]); err != nil {
			return err
		}
		written = end
	}
	for written < len(samples) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
		end := written + frameSamples
		if end > len(samples) {
			end = len(samples)
		}
		if err := player.Write(samples[written:end]); err != nil {
			return err
		}
		written = end
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(60 * time.Millisecond):
		return nil
	}
}
