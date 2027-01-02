package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var kills = flag.Int("kills", 10, "cuántas veces se mata al programa en cada directorio")

// El test necesita un proceso al que matar, y ese proceso es él mismo con esta variable.
const runAsWriter = "WRITER_DIR"

func TestMain(m *testing.M) {
	if dir := os.Getenv(runAsWriter); dir != "" {
		log.Fatal(run(dir))
	}
	os.Exit(m.Run())
}

func TestNothingSavedIsLostAfterKill9(t *testing.T) {
	var deaths, torn, temps atomic.Int64
	t.Run("dir", func(t *testing.T) {
		for i := range 4 {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				dir, saved := t.TempDir(), 0
				life := 200 * time.Millisecond
				for k := 0; k < *kills || saved < 100; k++ {
					if k >= *kills { // el PC va tan cargado que casi no le ha dado tiempo a guardar
						life *= 2
					}
					if life > 10*time.Second {
						t.Fatalf("solo ha llegado a guardar %d: se prueba poco", saved)
					}
					found, last, cut := killWriter(t, dir, rand.N(life))
					deaths.Add(1)
					if found >= 0 && found < saved {
						t.Fatalf("había dicho que tenía guardadas %d, y al volver hay %d", saved, found)
					}
					saved = max(saved, found, last)
					torn.Add(int64(cut))
					unfinished, _ := filepath.Glob(filepath.Join(dir, "notes", "*.tmp"))
					temps.Add(int64(len(unfinished)))
				}
				t.Logf("%d operaciones guardadas", saved)
			})
		}
	})
	t.Logf("%d muertes: %d cortaron una operación, y %d, una instantánea", deaths.Load(), torn.Load(), temps.Load())
}

// killWriter arranca el programa, lo mata cuando ha pasado life y lee lo que dijo: cuántas
// había al arrancar (-1 si no llegó a decirlo), las últimas que guardó y cuántas descartó.
func killWriter(t *testing.T, dir string, life time.Duration) (found, last, torn int) {
	t.Helper()
	writer := exec.Command(os.Args[0])
	writer.Env = append(os.Environ(), runAsWriter+"="+dir)
	var out, errors bytes.Buffer
	writer.Stdout, writer.Stderr = &out, &errors
	if err := writer.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(life)
	writer.Process.Signal(syscall.SIGKILL)
	writer.Wait()
	if status := writer.ProcessState.Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGKILL {
		t.Fatalf("el programa ha terminado solo: %v %s", writer.ProcessState, &errors)
	}
	found = -1
	for line := range strings.Lines(out.String()) {
		fmt.Sscanf(line, "operaciones a medio escribir, descartadas: %d", &torn)
		fmt.Sscanf(line, "al arrancar hay %d", &found)
		fmt.Sscanf(line, "guardadas %d", &last)
	}
	return found, last, torn
}
