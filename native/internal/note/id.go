// Package note es el núcleo de réplica: el estado de una nota y las operaciones que lo
// cambian. Dos réplicas que han aceptado las mismas operaciones tienen el mismo estado,
// llegaran en el orden que llegaran. No usa red, disco ni reloj, y es el mismo código en los
// servidores, en la línea de comandos y en el navegador.
//
// Los formatos son los del contrato 2.0 (docs/CONTRATO-2.0.md, secciones 3, 4 y 5.2).
package note

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
)

// ID identifica una operación y, si inserta un carácter, también a ese carácter. Se escribe
// contador@autor. El ID cero quiere decir "ninguno".
type ID struct {
	Counter int    // reloj de Lamport
	Author  string // usuario/dispositivo
}

const (
	userFormat = `[a-z][a-z0-9_-]{2,19}`
	nameFormat = userFormat + `/[0-9a-f]{16}` // un autor o una nota
)

var (
	validID   = regexp.MustCompile(`^([1-9][0-9]{0,14})@(` + nameFormat + `)$`)
	validName = regexp.MustCompile(`^` + nameFormat + `$`)
)

// ValidName dice si s tiene la forma de un autor o de una nota, que es la misma.
func ValidName(s string) bool { return validName.MatchString(s) }

// ParseID lee un id, y solo acepta los que tienen la forma del contrato.
func ParseID(s string) (ID, error) {
	m := validID.FindStringSubmatch(s)
	if m == nil {
		return ID{}, fmt.Errorf("id no válido: %q", s)
	}
	counter, err := strconv.Atoi(m[1])
	return ID{counter, m[2]}, err
}

func (id ID) String() string { return strconv.Itoa(id.Counter) + "@" + id.Author }

// Compare ordena los ids: primero por contador y, si empatan, por autor. Es un orden total y
// el mismo en todas las réplicas, pero no dice qué pasó antes (cap. 6).
func (id ID) Compare(other ID) int {
	return cmp.Or(cmp.Compare(id.Counter, other.Counter), cmp.Compare(id.Author, other.Author))
}

// Con estos dos métodos, un ID va en JSON como texto.
func (id ID) MarshalText() ([]byte, error) { return []byte(id.String()), nil }

func (id *ID) UnmarshalText(b []byte) (err error) {
	*id, err = ParseID(string(b))
	return err
}
