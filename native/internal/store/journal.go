package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Journal es un archivo de registros JSON, al que se le añade por el final o que se cambia
// entero. Ahí guarda sus notas un dispositivo de la línea de comandos.
type Journal struct {
	path string
	lock *os.File
}

// OpenJournal abre el diario que hay en un directorio o, si no existe, lo crea. Mientras esté
// abierto no lo puede usar otro proceso: serían dos dispositivos con la misma identidad, y
// acabarían dando el mismo número a operaciones distintas.
func OpenJournal(dir string) (*Journal, error) {
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	j := &Journal{filepath.Join(dir, "journal"), lock}
	// Si no existe lo crea vacío, y se asegura de que su nombre y el del directorio están en el disco.
	err = errors.Join(write(j.path, os.O_APPEND, nil), syncDir(dir), syncDir(filepath.Dir(dir)))
	if err != nil {
		j.Close()
		return nil, err
	}
	return j, nil
}

// Load devuelve los registros que hay. Se llama antes de añadir nada, porque quita del final lo
// que una caída dejara a medio escribir.
func (j *Journal) Load() ([][]byte, error) {
	c, err := read(j.path)
	if err == nil && c.torn {
		err = os.Truncate(j.path, c.size)
	}
	return c.lines, err
}

// Append añade registros, y no vuelve hasta que están en el disco.
func (j *Journal) Append(records ...[]byte) error {
	data, err := encode(records)
	if err != nil {
		return err
	}
	return write(j.path, os.O_APPEND, data)
}

// Replace deja estos registros en lugar de los que hubiera. Si cae a mitad, quedan los de antes.
func (j *Journal) Replace(records ...[]byte) error {
	data, err := encode(records)
	if err != nil {
		return err
	}
	return replaceAll(j.path, data)
}

// Close deja que otro proceso use el diario. Lo que se ha añadido ya está en el disco.
func (j *Journal) Close() error { return j.lock.Close() }

func encode(records [][]byte) (data []byte, err error) {
	for _, r := range records {
		if data, err = appendLine(data, json.RawMessage(r)); err != nil {
			return nil, err
		}
	}
	return data, nil
}
