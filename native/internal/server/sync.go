package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"concur/internal/api"
	"concur/internal/note"
	"concur/internal/store"
)

// request es un api.SyncRequest con las operaciones sin leer. Así, si las de una nota están mal,
// las demás siguen adelante.
type request struct {
	Notes map[string]update `json:"notes"`
}

type update struct {
	Vector note.Vector     `json:"vector"`
	Ops    json.RawMessage `json:"ops"`
}

// complete dice si no falta nada. Se mira toda antes de empezar, porque una petición rechazada
// no puede haber cambiado nada.
func (r request) complete() bool {
	for id, u := range r.Notes {
		if !note.ValidName(id) || u.Vector == nil || u.Ops == nil {
			return false
		}
	}
	return r.Notes != nil
}

// session dice qué dispositivo hace la petición. Todavía no hay cuentas ni firmas: la sesión es
// el propio autor, y el servidor se lo cree.
func session(r *http.Request) (author string, ok bool) {
	author, ok = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return author, ok && note.ValidName(author)
}

// sync atiende POST /v1/sync. Lo que falla en una sola nota va en el resultado de esa nota.
func (s *Server) sync(w http.ResponseWriter, r *http.Request) {
	client, ok := session(r)
	if !ok {
		reject(w, r, http.StatusUnauthorized, "bad_session")
		return
	}
	var req request
	if json.NewDecoder(r.Body).Decode(&req) != nil || !req.complete() {
		reject(w, r, http.StatusBadRequest, "bad_request")
		return
	}
	res := &reply{room: s.maxReply}
	res.Server, res.Notes = s.store.Node.ID, map[string]api.Result{}
	for id, u := range req.Notes {
		if err := s.syncNote(res, client, id, u); err != nil {
			s.log.Info("disk_failed", "error", err.Error())
			reject(w, r, http.StatusServiceUnavailable, "storage")
			return
		}
	}
	user, _, _ := strings.Cut(client, "/")
	for _, n := range s.store.Notes() {
		if _, sent := req.Notes[n.ID]; !sent && res.offer(n, user) {
			s.logSync(client, n.ID, nil, res.Notes[n.ID])
		}
	}
	respond(w, r, http.StatusOK, res.SyncResponse)
}

// syncNote guarda lo nuevo que trae el cliente de una nota y pone en la respuesta lo que le falta
// a él. Solo da un error si falla el disco.
func (s *Server) syncNote(res *reply, client, id string, u update) error {
	n, err := s.store.Note(id)
	if err != nil {
		return err
	}
	var ops, stored []note.Op
	if json.Unmarshal(u.Ops, &ops) != nil {
		res.Notes[id] = api.Result{Status: http.StatusBadRequest}
	} else if stored, err = exchange(res, n, client, u.Vector, ops); err != nil {
		return err
	}
	s.logSync(client, id, ops, res.Notes[id])
	if len(stored) > 0 {
		s.log.Info("ops_stored", "note", id, "ops", ids(stored))
	}
	return nil
}

// exchange hace con el cerrojo tomado todo lo que no se puede separar: mirar qué operaciones son
// nuevas, guardarlas y ver qué le falta al cliente. Si la misma operación llega dos veces a la
// vez, la segunda ya la encuentra. Aquí dentro no se usa nunca la red. Devuelve las nuevas.
func exchange(res *reply, n *store.Note, client string, have note.Vector, ops []note.Op) ([]note.Op, error) {
	n.Lock()
	defer n.Unlock()
	for _, op := range ops {
		if op.ID.Author != client {
			res.Notes[n.ID] = api.Result{Status: http.StatusForbidden}
			return nil, nil
		}
		if n.Validate(op) != nil {
			res.Notes[n.ID] = api.Result{Status: http.StatusBadRequest}
			return nil, nil
		}
	}
	stored, err := n.Apply(ops)
	if err != nil {
		return nil, err
	}
	if len(ops) > 0 {
		have[client] = ops[len(ops)-1].Seq // las que acaba de enviar también las tiene
	}
	res.add(n, have)
	return stored, nil
}

// reply es una respuesta a medio llenar. Una nota entra mientras quede sitio, así que la última
// puede pasarse.
type reply struct {
	api.SyncResponse
	room int
}

// add pone en la respuesta cómo está una nota y lo que le falta a quien tiene have. A quien no
// tiene nada se le da la nota entera: desde la tercera letra ocupa menos que sus operaciones. Si ya
// no cabe, avisa de que queda más, y el cliente vuelve a preguntar.
func (r *reply) add(n *store.Note, have note.Vector) {
	state := &api.State{Vector: n.Vector(), Ops: []note.Op{}}
	r.Notes[n.ID] = api.Result{Status: http.StatusOK, State: state}
	missing, err := n.Missing(have)
	switch {
	case err == nil && len(missing) == 0: // está al día
	case r.room <= 0:
		r.More = true
	case err == nil && len(have) > 0 && len(missing) <= api.MaxOps:
		state.Ops = missing
		r.room -= len(missing)
	default: // no tiene la nota, le falta mucho, o le falta algo que ya no está en el log
		snapshot := n.Snapshot()
		state.Ops, state.Snapshot = nil, &snapshot
		r.room -= len(snapshot.Text)
	}
}

// offer añade una nota que el dispositivo todavía no tiene, si el usuario es miembro, y dice si
// la ha añadido.
func (r *reply) offer(n *store.Note, user string) bool {
	n.Lock()
	defer n.Unlock()
	if n.Role(user) == "" || len(n.Vector()) == 0 { // no es suya, o todavía no tiene nada
		return false
	}
	if r.room <= 0 {
		r.More = true
		return false
	}
	r.add(n, nil)
	return true
}
