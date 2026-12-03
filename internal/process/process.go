package process

import (
	"fmt"
	"os/exec"
	"sync"
	"time"

	"hypercube/internal/events"
	"hypercube/internal/store"
)

type game struct {
	cmd     *exec.Cmd
	started time.Time
}

var (
	procMu sync.Mutex
	procs  = map[string]*game{}
	logBuf = map[string][]string{}
)

func Count() int {
	procMu.Lock()
	defer procMu.Unlock()
	return len(procs)
}

func Track(id string, cmd *exec.Cmd) time.Time {
	gp := &game{cmd: cmd, started: time.Now()}
	procMu.Lock()
	procs[id] = gp
	procMu.Unlock()
	return gp.started
}

func Untrack(id string) {
	procMu.Lock()
	delete(procs, id)
	procMu.Unlock()
}

func Running(id string) bool {
	procMu.Lock()
	defer procMu.Unlock()
	_, ok := procs[id]
	return ok
}

func AppendLog(id, line string) {
	procMu.Lock()
	b := append(logBuf[id], line)
	if len(b) > 5000 {
		b = b[len(b)-5000:]
	}
	logBuf[id] = b
	procMu.Unlock()
	events.Default.Emit("log", map[string]string{"instance": id, "line": line})
}

func Logs(id string) []string {
	procMu.Lock()
	defer procMu.Unlock()
	return append([]string{}, logBuf[id]...)
}

func ClearLogs(id string) {
	procMu.Lock()
	delete(logBuf, id)
	procMu.Unlock()
}

func EmitInstance(id string) {
	if in, ok := store.Default.Get(id); ok {
		in.Mods = nil
		events.Default.Emit("instance", map[string]any{"instance": in, "running": Running(id)})
	}
}

func Kill(id string) error {
	procMu.Lock()
	gp, ok := procs[id]
	procMu.Unlock()
	if !ok || gp.cmd.Process == nil {
		return fmt.Errorf("não está em execução")
	}
	return gp.cmd.Process.Kill()
}
