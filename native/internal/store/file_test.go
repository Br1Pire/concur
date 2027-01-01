package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func lines(t *testing.T, values ...any) []byte {
	t.Helper()
	var buf []byte
	for _, v := range values {
		var err error
		if buf, err = appendLine(buf, v); err != nil {
			t.Fatal(err)
		}
	}
	return buf
}

func get(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// cbf43926 es el valor de referencia del CRC-32, el de zip y PNG: la suma se puede comprobar
// con otras herramientas.
func TestLineFormat(t *testing.T) {
	if got := lines(t, 123456789); string(got) != "cbf43926 123456789\n" {
		t.Errorf("sale %q", got)
	}
}

// Una caída puede cortar en cualquier byte lo último que se estaba escribiendo.
func TestAFileCutAnywhereKeepsItsWholeLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	whole := lines(t, "uno", "dos", "tres")
	for size := range len(whole) + 1 {
		cut := whole[:size]
		put(t, path, cut)
		end := bytes.LastIndexByte(cut, '\n') + 1
		c, err := read(path)
		if err != nil || len(c.lines) != bytes.Count(cut, []byte("\n")) ||
			c.size != int64(end) || c.torn != (size > end) {
			t.Fatalf("de %q se lee %+v, %v", cut, c, err)
		}
	}
}

// Si cambia un solo bit de lo guardado, no se da por bueno.
func TestDamageIsNeverSilent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	whole := lines(t, "uno", "Joya", "tres")
	for i := range 8 * len(whole) {
		damaged := bytes.Clone(whole)
		damaged[i/8] ^= 1 << (i % 8)
		put(t, path, damaged)
		c, err := read(path)
		if i/8 == len(whole)-1 {
			// Es el único caso dudoso: sin el salto del final, parece una escritura a medias.
			if err != nil || !c.torn || len(c.lines) != 2 {
				t.Errorf("sin el último salto se lee %+v, %v", c, err)
			}
		} else if err == nil {
			t.Errorf("se da por bueno %q", damaged)
		}
	}
}

// En /dev/full no cabe nada. En /dev/null se puede escribir, pero no admite fsync: si write no
// lo pidiera, o no hiciera caso del error, aquí diría que todo ha ido bien.
func TestWriteSaysWhenTheDiskFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	for device, want := range map[string]error{"/dev/full": syscall.ENOSPC, "/dev/null": syscall.EINVAL} {
		for _, name := range []string{path, path + ".tmp"} {
			os.Remove(name)
			if err := os.Symlink(device, name); err != nil {
				t.Fatal(err)
			}
		}
		if err := write(path, os.O_APPEND, []byte("x")); !errors.Is(err, want) {
			t.Errorf("write en %s da %v", device, err)
		}
		if _, err := replace(path, "x"); !errors.Is(err, want) {
			t.Errorf("replace en %s da %v", device, err)
		}
		if target, err := os.Readlink(path); target != device {
			t.Errorf("replace ha fallado, y aun así ha cambiado el archivo: %q, %v", target, err)
		}
	}
}

// Antes de leer hay que llevar al disco lo que quedara pendiente, y /dev/null no admite fsync.
func TestReadWaitsForTheDisk(t *testing.T) {
	if _, err := read("/dev/null"); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("read en /dev/null da %v", err)
	}
}

func TestReplaceLeavesOneLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	put(t, path, lines(t, "lo de antes", "más"))
	put(t, path+".tmp", lines(t, "un intento anterior que no terminó, más largo que lo nuevo"))
	size, err := replace(path, "nuevo")
	if got := get(t, path); err != nil || !bytes.Equal(got, lines(t, "nuevo")) || size != int64(len(got)) {
		t.Errorf("queda %q, que ocupa %d (%v)", got, size, err)
	}
}
