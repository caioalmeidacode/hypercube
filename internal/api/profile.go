package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hypercube/internal/events"
	"hypercube/internal/profile"
	"hypercube/internal/server"
	"hypercube/internal/shell"
	"hypercube/internal/store"
)

func registerProfile(handle func(string, http.HandlerFunc), mux *http.ServeMux) {
	handle("POST /api/profile", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name string `json:"name"`
		}
		server.Decode(r, &b)
		name := strings.TrimSpace(b.Name)
		if !profile.ValidName.MatchString(name) {
			server.WriteError(w, fmt.Errorf("o nome deve ter de 3 a 16 caracteres: letras, números ou _"))
			return
		}
		store.Default.UpdateSettings(func(st *store.Settings) {
			if st.Profile.Created == 0 {
				st.Profile.Created = time.Now().Unix()
			}
			st.Profile.Name = name
			st.Profile.UUID = store.OfflineUUID(name)
			st.Profile.Updated = time.Now().UnixMilli()
		})
		ps := profile.PublicSettings()
		events.Default.Emit("profile", ps["profile"])
		server.WriteJSON(w, ps)
	})

	handle("POST /api/profile/avatar", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
		if err != nil || len(data) == 0 {
			server.WriteError(w, fmt.Errorf("imagem inválida"))
			return
		}
		ext := store.ImageExt(data)
		if ext == "" {
			server.WriteError(w, fmt.Errorf("use uma imagem PNG, JPG, WEBP ou GIF"))
			return
		}
		name := "avatar" + ext
		old := store.Default.Settings().Profile.Avatar
		if old != "" && old != name {
			os.Remove(filepath.Join(store.Default.Root, old))
		}
		if err := os.WriteFile(filepath.Join(store.Default.Root, name), data, 0o644); err != nil {
			server.WriteError(w, err)
			return
		}
		store.Default.UpdateSettings(func(st *store.Settings) {
			st.Profile.Avatar = name
			st.Profile.Updated = time.Now().UnixMilli()
		})
		ps := profile.PublicSettings()
		events.Default.Emit("profile", ps["profile"])
		server.WriteJSON(w, ps)
	})

	handle("DELETE /api/profile/avatar", func(w http.ResponseWriter, r *http.Request) {
		if a := store.Default.Settings().Profile.Avatar; a != "" {
			os.Remove(filepath.Join(store.Default.Root, a))
		}
		store.Default.UpdateSettings(func(st *store.Settings) { st.Profile.Avatar = ""; st.Profile.Updated = time.Now().UnixMilli() })
		ps := profile.PublicSettings()
		events.Default.Emit("profile", ps["profile"])
		server.WriteJSON(w, ps)
	})

	mux.HandleFunc("GET /api/profile/avatar", func(w http.ResponseWriter, r *http.Request) {
		a := store.Default.Settings().Profile.Avatar
		if a == "" || !server.SafeName.MatchString(a) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000")
		http.ServeFile(w, r, filepath.Join(store.Default.Root, a))
	})

	handle("POST /api/profile/export", func(w http.ResponseWriter, r *http.Request) {
		worlds := r.URL.Query().Get("worlds") != "0"
		p, _ := store.Default.Profile()
		name := p.Name
		if name == "" {
			name = "perfil"
		}
		dst := filepath.Join(profile.DownloadsDir(), fmt.Sprintf("Hypercube-%s-%s.hcbackup", name, time.Now().Format("2006-01-02-1504")))
		go func() {
			t := events.NewTask("Exportando perfil", "")
			err := profile.Export(t, dst, worlds)
			t.Finish(err)
			if err == nil {
				events.Default.Emit("toast", map[string]string{"kind": "ok", "text": "Backup salvo em " + dst})
				shell.RevealFile(dst)
			}
		}()
		server.WriteJSON(w, map[string]string{"path": dst})
	})

	handle("POST /api/profile/import", func(w http.ResponseWriter, r *http.Request) {
		tmp, err := os.CreateTemp(store.Default.CacheDir(), "import-*.zip")
		if err != nil {
			server.WriteError(w, err)
			return
		}
		_, err = io.Copy(tmp, r.Body)
		tmp.Close()
		if err != nil {
			os.Remove(tmp.Name())
			server.WriteError(w, err)
			return
		}
		useProfile := r.URL.Query().Get("profile") == "1"
		n, err := profile.Import(tmp.Name(), useProfile)
		os.Remove(tmp.Name())
		if err != nil {
			server.WriteError(w, err)
			return
		}
		ps := profile.PublicSettings()
		events.Default.Emit("profile", ps["profile"])
		server.WriteJSON(w, map[string]any{"instances": n, "profile": ps["profile"], "settings": ps["settings"]})
	})
}
