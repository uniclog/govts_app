package sonoryx

import (
	"context"
	"sync"
)

// previews holds the cancel of each running preview kind, so a Stop call or
// a new preview of the same kind ends the old one.
type previews struct {
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

func (p *previews) start(kind string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	if p.running == nil {
		p.running = make(map[string]context.CancelFunc)
	}
	if previous := p.running[kind]; previous != nil {
		previous()
	}
	p.running[kind] = cancel
	p.mu.Unlock()
	return ctx, cancel
}

func (p *previews) stop(kind string) {
	p.mu.Lock()
	if cancel := p.running[kind]; cancel != nil {
		cancel()
		delete(p.running, kind)
	}
	p.mu.Unlock()
}

func (p *previews) stopAll() {
	p.mu.Lock()
	for kind, cancel := range p.running {
		cancel()
		delete(p.running, kind)
	}
	p.mu.Unlock()
}

// TestMicrophone runs the microphone through the noise filter and voice
// gate without a connection until StopMicrophoneTest, Connect or Close;
// poll AudioMeter meanwhile. It blocks: call it on a background thread.
func (c *Client) TestMicrophone() error {
	ctx, cancel := c.previews.start("microphone")
	defer cancel()
	return c.sdk.Voice().TestMicrophone(ctx)
}

func (c *Client) StopMicrophoneTest() { c.previews.stop("microphone") }

// PreviewSounds plays the notifications of the current sound pack. It blocks
// until done or StopSoundPreview.
func (c *Client) PreviewSounds() error {
	ctx, cancel := c.previews.start("sound")
	defer cancel()
	return c.sdk.Sound().Preview(ctx)
}

// PreviewAnnouncements speaks every phrase; it shares StopSoundPreview with
// PreviewSounds.
func (c *Client) PreviewAnnouncements() error {
	ctx, cancel := c.previews.start("sound")
	defer cancel()
	return c.sdk.Sound().PreviewAnnouncements(ctx)
}

func (c *Client) StopSoundPreview() { c.previews.stop("sound") }
