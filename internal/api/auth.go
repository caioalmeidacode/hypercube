package api

import (
	"net/http"
	"strings"

	"hypercube/internal/auth"
	"hypercube/internal/events"
	"hypercube/internal/profile"
	"hypercube/internal/server"
	"hypercube/internal/store"
)

func registerAuth(handle func(string, http.HandlerFunc)) {
	handle("POST /api/mc/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			ClientID string `json:"clientId"`
		}
		server.Decode(r, &b)
		if cid := strings.TrimSpace(b.ClientID); cid != "" {
			store.Default.UpdateSettings(func(st *store.Settings) { st.MSClientID = cid })
		}
		dc, err := auth.McLoginStart()
		if err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]any{"code": dc.UserCode, "url": dc.VerificationURI, "expires": dc.ExpiresIn})
	})
	handle("POST /api/mc/cancel", func(w http.ResponseWriter, r *http.Request) {
		auth.McLoginCancel()
		server.WriteJSON(w, map[string]bool{"ok": true})
	})
	handle("DELETE /api/mc/account", func(w http.ResponseWriter, r *http.Request) {
		store.Default.UpdateSettings(func(st *store.Settings) { st.MCAccount = nil })
		ps := profile.PublicSettings()
		events.Default.Emit("mcaccount", ps["mcAccount"])
		server.WriteJSON(w, ps)
	})
}
