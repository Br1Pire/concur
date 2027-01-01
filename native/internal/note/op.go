package note

import (
	"errors"
	"unicode/utf8"
)

// Op es una operación sobre una nota. Hay tres clases, y cada una usa solo sus campos:
//
//	insertar    Char, detrás del carácter After; sin After, al principio del texto
//	borrar      Target, el carácter que se borra
//	dar valor   Set, el nombre de un dato de la nota, y Value
type Op struct {
	ID     ID     `json:"id"`
	Seq    int    `json:"seq"` // 1, 2, 3... entre las de su autor en esta nota, sin huecos
	After  ID     `json:"after,omitzero"`
	Char   string `json:"char,omitempty"`
	Target ID     `json:"target,omitzero"`
	Set    string `json:"set,omitempty"`
	Value  Value  `json:"value,omitempty"`
}

// Value es el valor de un dato, tal como se escribe en JSON: `"editor"`, `true`, `null`...
// Vacío quiere decir que no hay valor, que no es lo mismo que null.
type Value string

func (v Value) MarshalJSON() ([]byte, error)  { return []byte(v), nil }
func (v *Value) UnmarshalJSON(b []byte) error { *v = Value(b); return nil }

// needs devuelve el carácter que tiene que haber llegado antes que op. El ID cero es que no
// depende de ninguno.
func (op Op) needs() ID {
	if op.Target != (ID{}) {
		return op.Target
	}
	return op.After
}

// check mira que op esté bien formada, sin saber nada de la nota.
func (op Op) check() error {
	if op.ID == (ID{}) || op.Seq < 1 {
		return errors.New("a la operación le falta el id o el número")
	}
	// Quien hace la operación ya conocía el carácter del que depende, así que el contador de
	// ese carácter es menor. El orden del texto se apoya en esto.
	if op.needs().Counter >= op.ID.Counter {
		return errors.New("la operación depende de un carácter posterior a ella")
	}
	switch op {
	case Op{ID: op.ID, Seq: op.Seq, After: op.After, Char: op.Char}:
		if utf8.RuneCountInString(op.Char) != 1 {
			return errors.New("se inserta un solo carácter cada vez")
		}
	case Op{ID: op.ID, Seq: op.Seq, Target: op.Target}:
	case Op{ID: op.ID, Seq: op.Seq, Set: op.Set, Value: op.Value}:
		if op.Set == "" || op.Value == "" {
			return errors.New("falta el dato o su valor")
		}
	default:
		return errors.New("la operación mezcla campos de varias clases")
	}
	return nil
}
