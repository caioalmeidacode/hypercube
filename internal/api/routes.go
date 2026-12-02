package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hypercube/internal/app"
	"hypercube/internal/launcher"
	"hypercube/internal/server"
	"hypercube/internal/shell"
)

func Register(mux *http.ServeMux, token string) {

	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			t := r.Header.Get("X-Hypercube")
			if t == "" {
				t = r.URL.Query().Get("t")
			}
			if t != token {
				http.Error(w, "forbidden", 403)
				return
			}
			h(w, r)
		}
	}
	handle := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, guard(h)) }

	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hypercube")) })

	handle("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "stream unsupported", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		ch := launcher.Events.Subscribe()
		defer launcher.Events.Unsubscribe(ch)
		fmt.Fprintf(w, "retry: 1500\n\n")
		fl.Flush()
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case b := <-ch:
				w.Write([]byte("data: "))
				w.Write(b)
				w.Write([]byte("\n\n"))
				fl.Flush()
			case <-tick.C:
				w.Write([]byte(": ping\n\n"))
				fl.Flush()
			}
		}
	})

	handle("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		running := map[string]bool{}
		for _, in := range launcher.Data.List() {
			if launcher.IsRunning(in.ID) {
				running[in.ID] = true
			}
		}
		ps := launcher.PublicSettings()
		server.WriteJSON(w, map[string]any{
			"instances": launcher.Data.List(), "running": running, "tasks": launcher.TaskSnapshot(),
			"settings": ps["settings"], "profile": ps["profile"], "mcAccount": ps["mcAccount"],
			"version": app.Version, "dataDir": launcher.Data.Root,
		})
	})

	handle("GET /api/versions", func(w http.ResponseWriter, r *http.Request) {
		m, err := launcher.GetManifest()
		if err != nil {
			server.WriteError(w, fmt.Errorf("sem conexão com a Mojang: %w", err))
			return
		}
		server.WriteJSON(w, m)
	})

	handle("GET /api/loaders/{loader}", func(w http.ResponseWriter, r *http.Request) {
		lv, err := launcher.LoaderVersions(r.PathValue("loader"), r.URL.Query().Get("mc"))
		if err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, lv)
	})

	handle("POST /api/instances", func(w http.ResponseWriter, r *http.Request) {
		var in launcher.Instance
		if err := server.Decode(r, &in); err != nil {
			server.WriteError(w, err)
			return
		}
		in.ID = launcher.NewID()
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" {
			in.Name = "Minecraft " + in.MCVersion
		}
		if in.MCVersion == "" {
			server.WriteError(w, fmt.Errorf("escolha uma versão"))
			return
		}
		if in.Loader == "" {
			in.Loader = "vanilla"
		}
		in.Installed, in.VersionID, in.Mods, in.Modlists, in.Categories = false, "", nil, nil, nil
		if err := launcher.Data.Add(&in); err != nil {
			server.WriteError(w, err)
			return
		}
		go launcher.InstallInstance(in.ID)
		launcher.EmitInstance(in.ID)
		server.WriteJSON(w, in)
	})

	handle("GET /api/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		in, ok := launcher.Data.Get(r.PathValue("id"))
		if !ok {
			server.WriteError(w, server.ErrNotFound)
			return
		}
		in.Mods = nil
		server.WriteJSON(w, map[string]any{"instance": in, "running": launcher.IsRunning(in.ID)})
	})

	handle("PATCH /api/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		var p map[string]json.RawMessage
		if err := server.Decode(r, &p); err != nil {
			server.WriteError(w, err)
			return
		}
		id := r.PathValue("id")
		reinstall := false
		err := launcher.Data.Update(id, func(in *launcher.Instance) error {
			str := func(k string, dst *string) {
				if v, ok := p[k]; ok {
					json.Unmarshal(v, dst)
				}
			}
			str("name", &in.Name)
			str("icon", &in.Icon)
			str("jvmArgs", &in.JVMArgs)
			str("javaPath", &in.JavaPath)
			if v, ok := p["memoryMB"]; ok {
				json.Unmarshal(v, &in.MemoryMB)
			}
			oldMC, oldL, oldLV := in.MCVersion, in.Loader, in.LoaderVersion
			str("mcVersion", &in.MCVersion)
			str("loader", &in.Loader)
			str("loaderVersion", &in.LoaderVersion)
			if oldMC != in.MCVersion || oldL != in.Loader || oldLV != in.LoaderVersion {
				in.Installed = false
				in.VersionID = ""
				reinstall = true
			}
			return nil
		})
		if err != nil {
			server.WriteError(w, err)
			return
		}
		if reinstall {
			go launcher.InstallInstance(id)
		}
		launcher.EmitInstance(id)
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("DELETE /api/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if launcher.IsRunning(id) {
			server.WriteError(w, fmt.Errorf("feche o jogo primeiro"))
			return
		}
		if err := launcher.Data.Remove(id); err != nil {
			server.WriteError(w, err)
			return
		}
		launcher.Events.Emit("removed", id)
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/duplicate", func(w http.ResponseWriter, r *http.Request) {
		src, ok := launcher.Data.Get(r.PathValue("id"))
		if !ok {
			server.WriteError(w, server.ErrNotFound)
			return
		}
		cp := src
		cp.ID = launcher.NewID()
		cp.Name = src.Name + " (cópia)"
		cp.Created = time.Now().Unix()
		cp.LastPlayed, cp.Playtime = 0, 0
		if err := copyDir(launcher.Data.GameDir(src.ID), launcher.Data.GameDir(cp.ID)); err != nil {
			server.WriteError(w, err)
			return
		}
		if p := instanceIconFile(src.ID); p != "" {
			launcher.CopyFile(p, filepath.Join(launcher.Data.InstanceDir(cp.ID), filepath.Base(p)))
		}
		if err := launcher.Data.Add(&cp); err != nil {
			server.WriteError(w, err)
			return
		}
		launcher.EmitInstance(cp.ID)
		server.WriteJSON(w, cp)
	})

	handle("POST /api/instances/{id}/install", func(w http.ResponseWriter, r *http.Request) {
		go launcher.InstallInstance(r.PathValue("id"))
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/launch", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if launcher.IsRunning(id) {
			server.WriteError(w, fmt.Errorf("já está em execução"))
			return
		}
		if launcher.Data.Settings().MCAccount == nil {
			server.WriteError(w, launcher.ErrNeedAccount)
			return
		}
		go func() {
			if err := launcher.LaunchInstance(id); err != nil {
				launcher.AppendLog(id, "[Hypercube] ERRO: "+err.Error())
				launcher.Events.Emit("toast", map[string]string{"kind": "error", "text": err.Error()})
			}
		}()
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/kill", func(w http.ResponseWriter, r *http.Request) {
		if err := launcher.KillInstance(r.PathValue("id")); err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("GET /api/instances/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		server.WriteJSON(w, launcher.GetLogs(r.PathValue("id")))
	})

	handle("POST /api/instances/{id}/open", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, ok := launcher.Data.Get(id); !ok {
			server.WriteError(w, server.ErrNotFound)
			return
		}
		dir := launcher.Data.GameDir(id)
		switch sub := r.URL.Query().Get("sub"); sub {
		case "mods", "config", "saves", "resourcepacks", "shaderpacks", "logs", "screenshots", "crash-reports":
			dir = filepath.Join(dir, sub)
		}
		os.MkdirAll(dir, 0o755)
		shell.OpenPath(dir)
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/icon", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, ok := launcher.Data.Get(id); !ok {
			server.WriteError(w, server.ErrNotFound)
			return
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
		if err != nil || len(data) == 0 {
			server.WriteError(w, fmt.Errorf("imagem inválida"))
			return
		}
		ext := launcher.ImageExt(data)
		if ext == "" {
			server.WriteError(w, fmt.Errorf("use uma imagem PNG, JPG, WEBP ou GIF"))
			return
		}
		for _, old := range []string{".png", ".jpg", ".gif", ".webp"} {
			os.Remove(filepath.Join(launcher.Data.InstanceDir(id), "icon"+old))
		}
		if err := os.WriteFile(filepath.Join(launcher.Data.InstanceDir(id), "icon"+ext), data, 0o644); err != nil {
			server.WriteError(w, err)
			return
		}
		launcher.Data.Update(id, func(in *launcher.Instance) error {
			in.Icon = "custom:" + strconv.FormatInt(time.Now().UnixMilli(), 10)
			return nil
		})
		launcher.EmitInstance(id)
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/instances/{id}/icon", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !server.SafeName.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		if p := instanceIconFile(id); p != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000")
			http.ServeFile(w, r, p)
			return
		}
		http.NotFound(w, r)
	})

	handle("GET /api/instances/{id}/mods", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		modList, err := launcher.ScanMods(id)
		if err != nil {
			server.WriteError(w, err)
			return
		}
		in, _ := launcher.Data.Get(id)
		server.WriteJSON(w, map[string]any{
			"mods": modList, "categories": in.Categories, "modlists": in.Modlists, "activeModlist": in.ActiveModlist,
		})
	})

	handle("POST /api/instances/{id}/mods/toggle", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Keys    []string `json:"keys"`
			Enabled bool     `json:"enabled"`
		}
		if err := server.Decode(r, &b); err != nil {
			server.WriteError(w, err)
			return
		}
		if err := launcher.ToggleMods(r.PathValue("id"), b.Keys, b.Enabled); err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/mods/delete", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Keys []string `json:"keys"`
		}
		if err := server.Decode(r, &b); err != nil {
			server.WriteError(w, err)
			return
		}
		if err := launcher.DeleteMods(r.PathValue("id"), b.Keys); err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/mods/category", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Keys     []string `json:"keys"`
			Category string   `json:"category"`
		}
		if err := server.Decode(r, &b); err != nil {
			server.WriteError(w, err)
			return
		}
		if err := launcher.SetCategory(r.PathValue("id"), b.Keys, b.Category); err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/categories", func(w http.ResponseWriter, r *http.Request) {
		var op launcher.CategoryOp
		if err := server.Decode(r, &op); err != nil {
			server.WriteError(w, err)
			return
		}
		cid, err := launcher.ApplyCategoryOp(r.PathValue("id"), op)
		if err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]string{"id": cid})
	})

	handle("POST /api/instances/{id}/modlists", func(w http.ResponseWriter, r *http.Request) {
		var op launcher.ModlistOp
		if err := server.Decode(r, &op); err != nil {
			server.WriteError(w, err)
			return
		}
		if err := launcher.ApplyModlistOp(r.PathValue("id"), op); err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/instances/{id}/mods/copy", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Keys   []string `json:"keys"`
			Target string   `json:"target"`
		}
		if err := server.Decode(r, &b); err != nil {
			server.WriteError(w, err)
			return
		}
		n, err := launcher.CopyMods(r.PathValue("id"), b.Target, b.Keys)
		if err != nil {
			server.WriteError(w, err)
			return
		}
		launcher.Events.Emit("mods", b.Target)
		server.WriteJSON(w, map[string]int{"copied": n})
	})

	handle("POST /api/instances/{id}/mods/import", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := r.ParseMultipartForm(256 << 20); err != nil {
			server.WriteError(w, err)
			return
		}
		n := 0
		for _, fhs := range r.MultipartForm.File {
			for _, fh := range fhs {
				f, err := fh.Open()
				if err != nil {
					continue
				}
				if err := launcher.ImportModFile(id, fh.Filename, f); err != nil {
					f.Close()
					server.WriteError(w, err)
					return
				}
				f.Close()
				n++
			}
		}
		server.WriteJSON(w, map[string]int{"imported": n})
	})

	handle("POST /api/instances/{id}/mods/install", func(w http.ResponseWriter, r *http.Request) {
		var req launcher.InstallReq
		if err := server.Decode(r, &req); err != nil {
			server.WriteError(w, err)
			return
		}
		if err := launcher.InstallRemote(r.PathValue("id"), req); err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("GET /api/instances/{id}/mods/updates", func(w http.ResponseWriter, r *http.Request) {
		u, err := launcher.CheckUpdates(r.PathValue("id"))
		if err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, u)
	})

	handle("POST /api/instances/{id}/mods/update", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Key       string `json:"key"`
			VersionID string `json:"versionId"`
		}
		if err := server.Decode(r, &b); err != nil {
			server.WriteError(w, err)
			return
		}
		if err := launcher.UpdateMod(r.PathValue("id"), b.Key, b.VersionID); err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		off, _ := strconv.Atoi(q.Get("offset"))
		res, err := launcher.SearchMods(q.Get("source"), q.Get("q"), q.Get("mc"), q.Get("loader"), q.Get("sort"), off, q.Get("type"))
		if err != nil {
			server.WriteError(w, err)
			return
		}
		server.WriteJSON(w, res)
	})

	mux.HandleFunc("GET /api/icon/{file}", func(w http.ResponseWriter, r *http.Request) {
		f := r.PathValue("file")
		if !server.SafeName.MatchString(f) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFile(w, r, launcher.Data.CacheDir("icons", f))
	})

	handle("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var in launcher.Settings
		if err := server.Decode(r, &in); err != nil {
			server.WriteError(w, err)
			return
		}
		launcher.Data.UpdateSettings(func(st *launcher.Settings) {
			prof, acc := st.Profile, st.MCAccount
			*st = in
			st.Profile, st.MCAccount = prof, acc
			if st.Concurrency <= 0 || st.Concurrency > 64 {
				st.Concurrency = 12
			}
			if st.MemoryMB < 512 {
				st.MemoryMB = 512
			}
		})
		server.WriteJSON(w, launcher.PublicSettings())
	})

	launcher.RegisterProfileAPI(handle, mux)
	launcher.RegisterMCAuthAPI(handle)

	handle("POST /api/open-url", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			URL string `json:"url"`
		}
		server.Decode(r, &b)
		if strings.HasPrefix(b.URL, "https://") || strings.HasPrefix(b.URL, "http://") {
			shell.OpenURL(b.URL)
		}
		server.WriteJSON(w, map[string]bool{"ok": true})
	})

	handle("POST /api/open-data", func(w http.ResponseWriter, r *http.Request) {
		shell.OpenPath(launcher.Data.Root)
		server.WriteJSON(w, map[string]bool{"ok": true})
	})
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return launcher.CopyFile(p, target)
	})
}

func instanceIconFile(id string) string {
	for _, ext := range []string{".gif", ".png", ".jpg", ".webp"} {
		p := filepath.Join(launcher.Data.InstanceDir(id), "icon"+ext)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}
