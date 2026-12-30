package panel

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"time"
)

type control struct {
	Mode    string `json:"mode"`
	Until   int64  `json:"until,omitempty"`
	Busy    bool   `json:"busy"`
	Pending bool   `json:"pending"`
}

func (p *Panel) controlMessage() []byte {
	data, _ := json.Marshal(struct {
		Control control `json:"control"`
	}{p.control})
	return data
}

func (p *Panel) notify() {
	if len(p.viewers) > 0 {
		p.broadcast(p.controlMessage())
	}
}

// wait is called under p.mu. Opening a stream only reads the last picture.
func (p *Panel) wait(started, now time.Time) time.Duration {
	interval := p.config.Idle
	switch p.control.Mode {
	case "manual":
		if !p.control.Pending {
			return time.Hour
		}
	case "observe":
		until := time.UnixMilli(p.control.Until)
		if now.Before(until) {
			interval = p.config.Watched + time.Duration(len(p.servers))*50*time.Millisecond
			if !p.control.Pending {
				return min(started.Add(interval).Sub(now), until.Sub(now))
			}
		} else {
			p.control.Mode, p.control.Until = "economy", 0
			p.notify()
		}
	}
	if p.control.Pending {
		// Respect the remote minimum even on a burst of manual clicks.
		interval = time.Second
	}
	return started.Add(interval).Sub(now)
}

func (p *Panel) changeControl(w http.ResponseWriter, r *http.Request) {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !remote.Addr().IsLoopback() || r.Header.Get("X-Sonoryx-Panel") != "1" ||
		(r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "same-origin") {
		http.Error(w, "local panel only", http.StatusForbidden)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch mode := r.URL.Query().Get("mode"); mode {
	case "economy", "manual":
		p.control.Mode, p.control.Until = mode, 0
	case "observe":
		p.control.Mode = mode
		p.control.Until = time.Now().Add(5 * time.Minute).UnixMilli()
	case "refresh":
		if !p.control.Busy {
			p.control.Pending = true
		}
	default:
		http.Error(w, "unknown mode", http.StatusBadRequest)
		return
	}
	p.notify()
	select {
	case p.woken <- struct{}{}:
	default:
	}
	w.WriteHeader(http.StatusNoContent)
}
