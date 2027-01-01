package note

import (
	"fmt"
	"regexp"
)

// Además del texto, una nota tiene datos con nombre: el rol de cada miembro y si está en la
// papelera. Estos son los que existen, con sus valores (sección 4 del contrato).
var validData = regexp.MustCompile(
	`^(member/` + userFormat + `=("editor"|"reader"|null)|trash=(true|false))$`)

// Entry es el valor de un dato, con el id de la operación que lo escribió.
type Entry struct {
	ID    ID    `json:"id"`
	Value Value `json:"value"`
}

// Set da un valor a un dato de la nota y devuelve la operación.
func (n *Note) Set(author, name string, value Value) (Op, error) {
	return n.edit(author, Op{Set: name, Value: value})
}

// Validate dice si una edición nueva vale para esta nota. La comprueban el dispositivo que la
// hace y el servidor que la recibe de él. Apply no, porque una réplica tiene que admitir lo
// que otra ya aceptó: si lo rechazara, no podría aceptar nada más de ese autor.
func (n *Note) Validate(op Op) error {
	if err := op.check(); err != nil || op.Set == "" {
		return err
	}
	if op.Set == "member/"+n.owner || !validData.MatchString(op.Set+"="+string(op.Value)) {
		return fmt.Errorf("dato no válido: %s = %s", op.Set, op.Value)
	}
	return nil
}

// write guarda el valor de un dato. Entre varias escrituras gana la de id mayor, llegue en el
// orden que llegue: es una política, y de dos cambios hechos a la vez, uno se pierde.
func (n *Note) write(name string, e Entry) {
	if e.ID.Compare(n.meta[name].ID) > 0 {
		n.meta[name] = e
	}
}

// Role devuelve el rol de un usuario en la nota: "owner", "editor", "reader" o, si no es
// miembro, "".
func (n *Note) Role(user string) string {
	if user == n.owner {
		return "owner"
	}
	switch n.meta["member/"+user].Value {
	case `"editor"`:
		return "editor"
	case `"reader"`:
		return "reader"
	}
	return ""
}

// InTrash dice si la nota está en la papelera.
func (n *Note) InTrash() bool { return n.meta["trash"].Value == "true" }
