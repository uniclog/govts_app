package filetransfer

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"uniclog.io/sonoryx/apps/server/internal/modules"
	"uniclog.io/sonoryx/apps/server/internal/voice"
	"uniclog.io/sonoryx/internal/domain"
	api "uniclog.io/sonoryx/sdk/modules"
)

// SetModules is configured before the HTTP listener starts.
func (s *Server) SetModules(manager *modules.Manager) { s.modules = manager }

func (s *Server) moduleOwner(r *http.Request, actor voice.Session) bool {
	account, err := s.store.Account(r.Context(), actor.UserID)
	return err == nil && account.Owner && !account.Banned && !actor.Network && s.check(r.Context(), actor, domain.ChatTarget{}) == nil
}

func (s *Server) moduleAdmin(w http.ResponseWriter, r *http.Request, actor voice.Session) {
	if !s.moduleOwner(r, actor) {
		s.reject(w, 403, "forbidden")
		return
	}
	if s.modules == nil {
		s.reject(w, 503, "modules_unavailable")
		return
	}
	if r.Method == "GET" {
		jsonResponse(w, s.modules.View())
		return
	}
	if r.Method != "POST" {
		s.reject(w, 405, "method_not_allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, (api.MaxPackageBytes*4/3)+(16<<10))
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var request api.Request
	if d.Decode(&request) != nil || d.Decode(new(any)) != io.EOF {
		s.reject(w, 400, "invalid_module_request")
		return
	}
	prepared, err := modules.Prepare(r.Context(), request)
	if err != nil {
		s.reject(w, 400, err.Error())
		return
	}
	// Slow downloads/readers do not hold the policy gate. Recheck at commit.
	authorize := func() (func(), error) {
		s.policyGate.Lock()
		if !s.moduleOwner(r, actor) {
			s.policyGate.Unlock()
			return nil, errors.New("forbidden")
		}
		return s.policyGate.Unlock, nil
	}
	actorName := strconv.FormatInt(actor.UserID, 10)
	if prepared.Action == "test" {
		err = s.modules.Test(r.Context(), actorName, prepared.ID, authorize)
	} else {
		err = s.modules.Apply(r.Context(), actorName, prepared, authorize)
	}
	if err != nil {
		status := http.StatusBadRequest
		if err.Error() == "forbidden" {
			status = http.StatusForbidden
		}
		s.reject(w, status, err.Error())
		return
	}
	jsonResponse(w, s.modules.View())
}
