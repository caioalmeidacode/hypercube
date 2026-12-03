package profile

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"hypercube/internal/app"
	"hypercube/internal/events"
	"hypercube/internal/process"
	"hypercube/internal/server"
	"hypercube/internal/store"
)

var ValidName = regexp.MustCompile(`^[A-Za-z0-9_]{3,16}$`)

func PublicSettings() map[string]any {
	st := store.Default.Settings()
	p := st.Profile
	prof := map[string]any{"name": p.Name, "uuid": p.UUID, "created": p.Created, "avatar": ""}
	if p.Avatar != "" {
		prof["avatar"] = fmt.Sprintf("/api/profile/avatar?v=%d", p.Updated)
	}
	var mc any
	if a := st.MCAccount; a != nil {
		mc = map[string]string{"name": a.Name, "uuid": a.UUID}
	}
	st.MCAccount = nil
	return map[string]any{"settings": st, "profile": prof, "mcAccount": mc}
}

func DownloadsDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		d := filepath.Join(home, "Downloads")
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
		return home
	}
	return store.Default.Root
}

const backupManifest = "hypercube-backup.json"

func Export(t *events.Task, dst string, worlds bool) error {
	root := store.Default.Root
	var files []string
	var total int64
	skip := func(rel string) bool {
		parts := strings.Split(filepath.ToSlash(rel), "/")

		if len(parts) >= 3 && (parts[2] == "natives" || parts[2] == "launch.args") {
			return true
		}
		if len(parts) >= 4 && parts[2] == "minecraft" {
			switch parts[3] {
			case "logs", "crash-reports", ".cache", "webcache2":
				return true
			case "saves":
				return !worlds
			}
		}
		return false
	}
	filepath.Walk(filepath.Join(root, "instances"), func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if skip(rel) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() {
			files = append(files, rel)
			total += info.Size()
		}
		return nil
	})
	st := store.Default.Settings()
	st.MCAccount = nil
	if st.Profile.Avatar != "" {
		files = append(files, st.Profile.Avatar)
	}
	t.Stage(fmt.Sprintf("%d arquivos", len(files)), total)

	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	man, _ := json.MarshalIndent(map[string]any{
		"app": "Hypercube", "version": app.Version, "exported": time.Now().Format(time.RFC3339),
		"settings": st, "instances": len(store.Default.List()),
	}, "", "  ")
	mw, _ := zw.Create(backupManifest)
	mw.Write(man)
	for _, rel := range files {
		src, err := os.Open(filepath.Join(root, rel))
		if err != nil {
			continue
		}
		info, _ := src.Stat()
		hdr, _ := zip.FileInfoHeader(info)
		hdr.Name = filepath.ToSlash(rel)
		low := strings.ToLower(rel)
		if strings.HasSuffix(low, ".jar") || strings.HasSuffix(low, ".zip") || strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".gif") || strings.HasSuffix(low, ".disabled") {
			hdr.Method = zip.Store
		} else {
			hdr.Method = zip.Deflate
		}
		zf, err := zw.CreateHeader(hdr)
		if err == nil {
			n, _ := io.Copy(zf, src)
			t.Add(n)
		}
		src.Close()
	}
	if err := zw.Close(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	f.Close()
	return os.Rename(tmp, dst)
}

func Import(path string, useProfile bool) (int, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return 0, fmt.Errorf("arquivo de backup inválido")
	}
	defer zr.Close()
	var man struct {
		Settings store.Settings `json:"settings"`
	}
	found := false
	for _, f := range zr.File {
		if f.Name == backupManifest {
			rc, _ := f.Open()
			json.NewDecoder(rc).Decode(&man)
			rc.Close()
			found = true
		}
	}
	if !found {
		return 0, fmt.Errorf("este arquivo não é um backup do Hypercube")
	}

	idMap := map[string]string{}
	for _, f := range zr.File {
		parts := strings.Split(f.Name, "/")
		if len(parts) >= 3 && parts[0] == "instances" && server.SafeName.MatchString(parts[1]) {
			if _, ok := idMap[parts[1]]; ok {
				continue
			}
			nid := parts[1]
			if _, err := os.Stat(store.Default.InstanceDir(nid)); err == nil {
				nid = store.NewID()
			}
			idMap[parts[1]] = nid
		}
	}
	root := store.Default.Root
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Name == backupManifest {
			continue
		}
		name := filepath.ToSlash(filepath.Clean(f.Name))
		parts := strings.Split(name, "/")
		var target string
		switch {
		case len(parts) >= 3 && parts[0] == "instances":
			nid, ok := idMap[parts[1]]
			if !ok {
				continue
			}
			target = filepath.Join(append([]string{root, "instances", nid}, parts[2:]...)...)
		case len(parts) == 1 && strings.HasPrefix(parts[0], "avatar.") && useProfile:
			target = filepath.Join(root, parts[0])
		default:
			continue
		}
		if strings.Contains(name, "..") || !strings.HasPrefix(target, filepath.Clean(root)+string(os.PathSeparator)) {
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0o755)
		rc, err := f.Open()
		if err != nil {
			continue
		}
		out, err := os.Create(target)
		if err == nil {
			io.Copy(out, rc)
			out.Close()
		}
		rc.Close()
	}

	for old, nid := range idMap {
		p := filepath.Join(store.Default.InstanceDir(nid), "instance.json")
		var inst store.Instance
		if store.ReadJSON(p, &inst) == nil {
			inst.ID = nid
			if old != nid {
				inst.Name += " (importada)"
			}
			store.WriteJSON(p, inst)
		}
	}
	store.Default.ReloadInstances()
	for _, nid := range idMap {
		process.EmitInstance(nid)
	}
	if useProfile {
		store.Default.UpdateSettings(func(st *store.Settings) {
			prof := man.Settings.Profile
			acc := st.MCAccount
			*st = man.Settings
			st.MCAccount = acc
			st.Legacy = nil
			if prof.Name != "" {
				prof.UUID = store.OfflineUUID(prof.Name)
				prof.Updated = time.Now().UnixMilli()
			}
			st.Profile = prof
			if st.Concurrency <= 0 {
				st.Concurrency = 12
			}
			if st.MemoryMB < 512 {
				st.MemoryMB = 4096
			}
		})
	}
	return len(idMap), nil
}
