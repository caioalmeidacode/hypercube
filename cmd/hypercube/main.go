package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hypercube/internal/api"
	"hypercube/internal/events"
	"hypercube/internal/process"
	"hypercube/internal/server"
	"hypercube/internal/shell"
	"hypercube/internal/store"
	"hypercube/web"
)

func main() {
	noWindow := flag.Bool("no-window", false, "não abrir janela (apenas servidor)")
	dataFlag := flag.String("data", "", "pasta de dados")
	portFlag := flag.Int("port", 0, "porta fixa")
	flag.Parse()

	root := shell.DataRoot()
	if *dataFlag != "" {
		root = *dataFlag
	}
	os.MkdirAll(root, 0o755)

	var prev shell.Session
	if store.ReadJSON(filepath.Join(root, "session.json"), &prev) == nil && prev.Port > 0 {
		c := http.Client{Timeout: 800 * time.Millisecond}
		if resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping", prev.Port)); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				if !*noWindow {
					shell.OpenWindow(root, fmt.Sprintf("http://127.0.0.1:%d/?t=%s", prev.Port, prev.Token), nil)
				}
				return
			}
		}
	}

	var err error
	store.Default, err = store.Open(root)
	if err != nil {
		shell.Fatal("Não foi possível abrir a pasta de dados:\n" + err.Error())
	}

	tb := make([]byte, 16)
	rand.Read(tb)
	token := hex.EncodeToString(tb)

	mux := http.NewServeMux()
	api.Register(mux, token)
	files := http.FileServer(http.FS(web.Files))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Cache-Control", "public, max-age=31536000")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})

	ln, err := server.Listen(*portFlag)
	if err != nil {
		shell.Fatal("Não foi possível iniciar o servidor local:\n" + err.Error())
	}
	port := ln.Addr().(*net.TCPAddr).Port
	store.WriteJSON(filepath.Join(root, "session.json"), shell.Session{Port: port, Token: token})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)

	url := fmt.Sprintf("http://127.0.0.1:%d/?t=%s", port, token)
	if *noWindow {
		fmt.Println("Hypercube rodando em", url)
		select {}
	}

	windowClosed := make(chan struct{}, 1)
	shell.OpenWindow(root, url, windowClosed)
	shell.StartIconFixer()

	start := time.Now()
	for {
		time.Sleep(2 * time.Second)
		ever, idle := events.Default.Idle()
		busy := process.Count() > 0 || events.RunningTasks() > 0
		if events.Default.Count() > 0 || busy {
			continue
		}
		if !ever && time.Since(start) < 90*time.Second {
			continue
		}
		if ever && idle < 6*time.Second {
			continue
		}
		break
	}
	os.Remove(filepath.Join(root, "session.json"))
}
