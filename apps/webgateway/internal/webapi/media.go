package webapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"uniclog.io/sonoryx/internal/mediasignal"
	"uniclog.io/sonoryx/sdk/screen"
)

const maxMediaRequest = 256 << 10

// mediaScreen returns the screen client of the request's session. The
// gateway pins the configured media key in each account's settings, so the
// SDK checks the server's key against it before every publish or subscribe.
func (h *handler) mediaScreen(w http.ResponseWriter, r *http.Request) *screen.Client {
	if h.cfg.MediaFingerprint == "" {
		fail(w, http.StatusNotFound, "На шлюзе отключена демонстрация экрана")
		return nil
	}
	s := h.require(w, r)
	if s == nil {
		return nil
	}
	return s.Client.Screen()
}

func (h *handler) mediaCapabilities(w http.ResponseWriter, r *http.Request) {
	client := h.mediaScreen(w, r)
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	caps, err := client.Capabilities(ctx)
	mediaReply(w, caps, err)
}

func validMediaOffer(offer mediasignal.SessionDescription) bool {
	return offer.Type == "offer" && offer.SDP != ""
}

func parseStreamID(value string) (uint64, bool) {
	id, err := strconv.ParseUint(value, 10, 64)
	return id, err == nil && id != 0 && decimal(id) == value
}

func sdpOf(d mediasignal.SessionDescription) screen.SessionDescription {
	return screen.SessionDescription{Type: d.Type, SDP: d.SDP}
}

func wireSDP(d screen.SessionDescription) mediasignal.SessionDescription {
	return mediasignal.SessionDescription{Type: d.Type, SDP: d.SDP}
}

func (h *handler) mediaPublish(w http.ResponseWriter, r *http.Request) {
	if !h.origin(w, r) {
		return
	}
	client := h.mediaScreen(w, r)
	if client == nil {
		return
	}
	var input mediasignal.PublishRequest
	if !readJSON(w, r, maxMediaRequest, &input) {
		return
	}
	if !validMediaOffer(input.Offer) {
		fail(w, http.StatusBadRequest, "Некорректное предложение WebRTC")
		return
	}
	runMedia(w, r, func(ctx context.Context) (any, error) {
		id, answer, err := client.Share(ctx, sdpOf(input.Offer))
		if err != nil {
			return nil, err
		}
		return mediasignal.PublishResponse{StreamID: decimal(id), Answer: wireSDP(answer)}, nil
	})
}

func (h *handler) mediaSubscribe(w http.ResponseWriter, r *http.Request) {
	if !h.origin(w, r) {
		return
	}
	client := h.mediaScreen(w, r)
	if client == nil {
		return
	}
	var input mediasignal.SubscribeRequest
	if !readJSON(w, r, maxMediaRequest, &input) {
		return
	}
	stream, ok := parseStreamID(input.StreamID)
	if !validMediaOffer(input.Offer) || !ok || !requestID.MatchString(input.SubscriberID) {
		fail(w, http.StatusBadRequest, "Некорректный запрос просмотра")
		return
	}
	runMedia(w, r, func(ctx context.Context) (any, error) {
		answer, err := client.Watch(ctx, stream, input.SubscriberID, sdpOf(input.Offer))
		if err != nil {
			return nil, err
		}
		return mediasignal.SubscribeResponse{Answer: wireSDP(answer)}, nil
	})
}

func (h *handler) mediaStop(w http.ResponseWriter, r *http.Request)        { h.endMedia(w, r, true) }
func (h *handler) mediaUnsubscribe(w http.ResponseWriter, r *http.Request) { h.endMedia(w, r, false) }

func (h *handler) endMedia(w http.ResponseWriter, r *http.Request, stop bool) {
	if !h.origin(w, r) {
		return
	}
	client := h.mediaScreen(w, r)
	if client == nil {
		return
	}
	var input mediasignal.StreamRequest
	if !readJSON(w, r, 1024, &input) {
		return
	}
	stream, ok := parseStreamID(input.StreamID)
	if !ok || (stop && input.SubscriberID != "") || (!stop && !requestID.MatchString(input.SubscriberID)) {
		fail(w, http.StatusBadRequest, "Некорректный идентификатор демонстрации")
		return
	}
	runMedia(w, r, func(ctx context.Context) (any, error) {
		if stop {
			return nil, client.StopSharing(ctx, stream)
		}
		return nil, client.StopWatching(ctx, stream, input.SubscriberID)
	})
}

func runMedia(w http.ResponseWriter, r *http.Request, call func(context.Context) (any, error)) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(22 * time.Second))
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	value, err := call(ctx)
	mediaReply(w, value, err)
}

func mediaReply(w http.ResponseWriter, value any, err error) {
	if err != nil {
		fail(w, http.StatusConflict, "Sonoryx отклонил запрос демонстрации экрана")
		return
	}
	if value == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if raw, ok := value.(json.RawMessage); ok && len(raw) == 0 {
		fail(w, http.StatusBadGateway, "Sonoryx вернул пустые параметры демонстрации")
		return
	}
	jsonReply(w, http.StatusOK, value)
}
