package main

import (
	"errors"
	"net/http"

	"kindle-desk/panel/internal/managed"
)

// Read again at the point of use. A pause never changes the saved link or
// the connector snapshot, so the same worker can resume after a rule lifts.
var currentPolicy = managed.Load

const managedOff = managed.Disabled

func (c *connector) permitted() bool {
	return currentPolicy().Allows(c.view.ID)
}

func connectorAccess(id string) error {
	p := currentPolicy()
	if !p.Allows(id) {
		return errors.New(p.Message())
	}
	return nil
}

func managedList(mac bool, rows []connectorView) map[string]any {
	p := currentPolicy()
	for i, v := range rows {
		if !p.Allows(v.ID) {
			rows[i] = connectorView{ID: v.ID, Name: v.Name, About: v.About, Status: managedOff}
		}
	}
	result := map[string]any{"mac": mac, "connectors": rows}
	if p.Reason != "" {
		result["managed"] = p.Reason
	}
	return result
}

func managedStatus(v *connectorView) *connectorView {
	if currentPolicy().Allows(v.ID) {
		return v
	}
	return &connectorView{ID: v.ID, Status: managedOff}
}

func denyManaged(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	controlFail(w, http.StatusForbidden, err.Error())
	return true
}

// The native window and other clients can use the private socket without
// going through Connectors. Leave the stored calendar and local desk readable.
func managedControl(mux *http.ServeMux) http.Handler {
	mux.HandleFunc("POST /calendar-access", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		switch r.URL.Path {
		case "/calendar", "/calendar-access":
			err = connectorAccess("calendars")
		case "/agenda":
			if r.Method == "PUT" {
				err = connectorAccess("calendars")
			}
		case "/reminders":
			err = connectorAccess("reminders")
		case "/notes":
			err = connectorAccess("notes")
		case "/screenshot":
			if p := currentPolicy(); !p.Screenshots {
				err = errors.New(p.Message())
			}
		case "/pair":
			err = pairingAccess()
		}
		if !denyManaged(w, err) {
			mux.ServeHTTP(w, r)
		}
	})
}

func pairingAccess() error {
	if p := currentPolicy(); !p.Pairing {
		return errors.New(p.Message())
	}
	return nil
}

func managedLink(action string) error {
	switch action {
	case "create", "enroll", "addresses", "endpoints", "discover", "serve", "receive", "check", "backup":
		return pairingAccess()
	}
	return nil
}

// Keep the socket's usual opt-in check. When a rule blocks the external
// timer, let the local timer finish. It has no external block ID.
func needsTimerOptIn(op fields) bool {
	return deskEnum(op["kind"], "Follow") ||
		deskEnum(op["kind"], "Finish") && (op["id"] != nil || currentPolicy().Allows("kitestring"))
}

func managedDeskLink(link deskLink) deskLink {
	p := currentPolicy()
	if !p.Pairing {
		link.now, link.screen = nil, nil
		if link.status != nil {
			link.status = func() (string, int64) { return "managed", 0 }
		}
	} else if !p.Screenshots {
		link.screen = nil
	}
	return link
}

func feedAllowed(path string) bool {
	switch path {
	case "/v2/busy":
		return currentPolicy().Allows("calendars")
	case "/v2/timer":
		return currentPolicy().Allows("kitestring")
	}
	return true
}
