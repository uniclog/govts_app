package webapi

import (
	"net/http"
	"strconv"
	"time"

	"uniclog.io/sonoryx/sdk/admin"
	"uniclog.io/sonoryx/sdk/modules"
)

func (h *handler) modules(w http.ResponseWriter, r *http.Request) {
	// Same-origin GET requests can omit Origin. Validate it when present
	// and require it for mutations.
	if (r.Method == http.MethodPost || len(r.Header.Values("Origin")) != 0) && !h.origin(w, r) {
		return
	}
	s := h.require(w, r)
	if s == nil {
		return
	}
	state := s.Client.State()
	if state.Permissions&admin.PermissionOwner == 0 || state.SessionID == 0 || r.Header.Get("X-Sonoryx-Voice-Session") != strconv.FormatUint(state.SessionID, 10) {
		fail(w, http.StatusForbidden, "forbidden")
		return
	}
	var input *modules.Request
	if r.Method == http.MethodPost {
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Now().Add(modules.AdminTimeout))
		_ = controller.SetWriteDeadline(time.Now().Add(modules.AdminTimeout + 5*time.Second))
		var body modules.Request
		if !readJSON(w, r, (modules.MaxPackageBytes*4/3)+(16<<10), &body) {
			return
		}
		input = &body
	}
	view, err := s.Client.Admin().WithContext(s.Client.Chat().Context()).Modules(r.Context(), input)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonReply(w, http.StatusOK, view)
}
