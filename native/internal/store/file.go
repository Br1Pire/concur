package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Todos los archivos están hechos de líneas, y cada una es un JSON con su suma de
// comprobación delante:
//
//	8d3a61f0 {"id":"42@alice/7f3a","seq":17,"after":"41@bob/c2e1","char":"x"}

// appendLine añade a buf la línea de v.
func appendLine(buf []byte, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(buf, "%s %s\n", checksum(data), data), nil
}

func checksum(data []byte) string { return fmt.Sprintf("%08x", crc32.ChecksumIEEE(data)) }

// contents es lo que hay en un archivo.
type contents struct {
	lines [][]byte // el JSON de cada línea
	size  int64    // lo que ocupan todas
	torn  bool     // detrás hay una línea a medio escribir, que no se cuenta
}

// read lee un archivo. Una línea sin terminar es lo que deja una escritura a medias, y como
// nadie ha contado con ella, se puede descartar. Una línea terminada cuya suma no cuadra es
// otra cosa: lo que se guardó ha cambiado en el disco, y eso es un error.
func read(path string) (c contents, err error) {
	rest, err := readDisk(path)
	if err != nil {
		return c, err
	}
	for len(rest) > 0 {
		line, after, whole := bytes.Cut(rest, []byte("\n"))
		if !whole {
			c.torn = true
			break
		}
		sum, data, _ := bytes.Cut(line, []byte(" "))
		if string(sum) != checksum(data) {
			return c, fmt.Errorf("%s: la línea %d está dañada", path, len(c.lines)+1)
		}
		c.lines = append(c.lines, data)
		c.size += int64(len(line)) + 1
		rest = after
	}
	return c, nil
}

// readDisk lee lo que un archivo tiene en el disco. No basta con leerlo sin más, porque el
// sistema responde con la copia que guarda en memoria, y ahí puede haber algo que no llegó al
// disco: lo que escribió un proceso que cayó antes del fsync, o lo de un fsync que falló. Se
// guarda lo que esté pendiente, se tira esa copia y se lee.
func readDisk(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return nil, err
	}
	const dontNeed = 4 // POSIX_FADV_DONTNEED
	if _, _, errno := syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, dontNeed, 0, 0); errno != 0 {
		return nil, errno
	}
	return io.ReadAll(f)
}

// readOne deja en v el JSON de un archivo de una sola línea, y devuelve lo que ocupa.
func readOne(path string, v any) (size int64, err error) {
	c, err := read(path)
	if err != nil {
		return 0, err
	}
	if len(c.lines) != 1 || c.torn {
		return 0, fmt.Errorf("%s: está dañado", path)
	}
	return c.size, json.Unmarshal(c.lines[0], v)
}

// write escribe data en un archivo y no vuelve hasta que está en el disco. Sin fsync, lo
// escrito se queda un rato en la memoria del sistema, y un apagón se lo lleva.
func write(path string, flag int, data []byte) error {
	f, err := os.OpenFile(path, flag|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

// replace deja en un archivo una sola línea, la de v, en lugar de lo que hubiera, y devuelve lo
// que ocupa.
func replace(path string, v any) (size int64, err error) {
	line, err := appendLine(nil, v)
	if err != nil {
		return 0, err
	}
	return int64(len(line)), replaceAll(path, line)
}

// replaceAll deja data en un archivo, en lugar de lo que hubiera. Si el proceso cae a mitad,
// queda lo de antes o lo de ahora, nunca una mezcla.
func replaceAll(path string, data []byte) error {
	if err := write(path+".tmp", os.O_TRUNC, data); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// syncDir lleva al disco los nombres que hay en un directorio. El fsync de un archivo guarda
// lo que tiene dentro, pero no asegura que se encuentre por su nombre.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
