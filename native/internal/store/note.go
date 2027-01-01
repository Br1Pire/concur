package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"concur/internal/note"
)

// Note es una nota guardada. Se lee como cualquier réplica, y solo se cambia con Apply.
type Note struct {
	*note.Note
	ID      string
	store   *Store
	path    string // sin la extensión
	logSize int64
}

// Apply acepta las operaciones nuevas de ops y las devuelve. Primero las escribe en el disco,
// con un solo fsync para todas, y después las aplica. Si da un error, no ha aceptado ninguna.
//
// Tapa al Apply de la réplica, que solo cambia la memoria.
func (n *Note) Apply(ops []note.Op) ([]note.Op, error) {
	accepted, err := n.Acceptable(ops)
	if err != nil || len(accepted) == 0 {
		return nil, err
	}
	if err := n.save(accepted); err != nil {
		return nil, err
	}
	for _, op := range accepted {
		n.Note.Apply(op) // no da error: Acceptable ya la ha comprobado
	}
	return accepted, nil
}

// save añade operaciones al log y no vuelve hasta que están en el disco.
func (n *Note) save(ops []note.Op) (err error) {
	var buf []byte
	for _, op := range ops {
		if buf, err = appendLine(buf, op); err != nil {
			return err
		}
	}
	if err := write(n.path+".log", os.O_APPEND, buf); err != nil {
		return err
	}
	if n.logSize == 0 { // el archivo puede ser nuevo
		if err := syncDir(filepath.Dir(n.path)); err != nil {
			return err
		}
	}
	n.logSize += int64(len(buf))
	return nil
}

// load rehace la nota con lo que hay en el disco.
func (n *Note) load() error {
	log, err := read(n.path + ".log")
	if err != nil {
		return err
	}
	for i, line := range log.lines {
		if err := n.replay(line); err != nil {
			return fmt.Errorf("%s.log, línea %d: %w", n.path, i+1, err)
		}
	}
	n.logSize = log.size
	if log.torn {
		n.store.Torn = append(n.store.Torn, n.ID)
		// Si se quedara, lo siguiente que se escribiera iría en esa misma línea.
		return os.Truncate(n.path+".log", log.size)
	}
	return nil
}

// replay aplica una operación que ya estaba en el log.
func (n *Note) replay(line []byte) error {
	var op note.Op
	if err := json.Unmarshal(line, &op); err != nil {
		return err
	}
	result, err := n.Note.Apply(op)
	if result == note.Gap {
		return fmt.Errorf("falta la operación %d de %s", op.Seq-1, op.ID.Author)
	}
	return err
}
