package api

import (
	"fmt"

	"concur/internal/note"
)

// Los mensajes de la sección 5 del contrato 2.0.

// MaxOps es cuántas operaciones caben en una petición.
const MaxOps = 1000

// SyncRequest es lo que envía un dispositivo: cómo va en cada nota que tiene.
type SyncRequest struct {
	Notes map[string]Update `json:"notes"`
}

// Update trae las operaciones propias que le faltan al servidor, y dice cuáles tiene ya el
// dispositivo, sin contar esas.
type Update struct {
	Vector note.Vector `json:"vector"`
	Ops    []note.Op   `json:"ops"`
}

// SyncResponse es lo que responde el servidor, con un resultado por nota.
type SyncResponse struct {
	Server     string            `json:"server"`
	CanConfirm bool              `json:"can_confirm"`
	More       bool              `json:"more"` // queda más por recibir
	Notes      map[string]Result `json:"notes"`
}

// Result dice qué ha pasado con una nota, con los códigos de HTTP. State es nil cuando el
// servidor no dice cómo está la nota, por ejemplo porque el usuario no puede leerla.
type Result struct {
	Status int `json:"status"`
	*State
}

// State es cómo está una nota en el servidor, y lo que le falta al dispositivo: Ops o, si no tiene
// la nota o le falta mucho, Snapshot.
type State struct {
	Confirmed int            `json:"confirmed"` // hasta qué número, de las del dispositivo
	Vector    note.Vector    `json:"vector"`
	Ops       []note.Op      `json:"ops,omitzero"`
	Snapshot  *note.Snapshot `json:"snapshot,omitzero"`
}

// Cluster es la lista de servidores.
type Cluster struct {
	Servers []Server `json:"servers"`
}

type Server struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// Error es una petición rechazada entera. Status no va en el cuerpo, porque es el código HTTP.
type Error struct {
	Status int    `json:"-"`
	Code   string `json:"error"`
}

func (e Error) Error() string { return fmt.Sprintf("el servidor responde %d %s", e.Status, e.Code) }
