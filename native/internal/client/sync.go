package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"concur/internal/api"
	"concur/internal/note"
)

const (
	interval = 500 * time.Millisecond // entre una sincronización y la siguiente
	timeout  = 2 * time.Second        // lo que se espera una respuesta
)

// Run sincroniza hasta que acabe ctx: cada medio segundo y justo después de cada edición. Al acabar
// cada intento llama a synced. Hay uno solo en curso, así que lo que se edite mientras tanto va
// junto en el siguiente.
func (c *Client) Run(ctx context.Context, synced func(error)) {
	for {
		more, err := c.Sync(ctx)
		synced(err)
		if more {
			continue
		}
		edited := c.edited
		if err != nil {
			edited = nil // si el servidor no responde, escribir no adelanta el siguiente intento
		}
		select {
		case <-ctx.Done():
			return
		case <-edited:
		case <-time.After(interval):
		}
	}
}

// Sync hace un intento de sincronizar, y dice si queda más por enviar o por recibir. No puede
// haber dos a la vez.
//
// Si no llega la respuesta, no se sabe si el servidor guardó las ediciones. No hace falta saberlo:
// siguen pendientes, se vuelven a enviar con los mismos ids, y el servidor ignora las que ya tenga.
func (c *Client) Sync(ctx context.Context) (more bool, err error) {
	req, err := c.request()
	if err != nil {
		return false, err
	}
	res, err := c.post(ctx, req)
	if err != nil {
		return false, err
	}
	return c.receive(res)
}

// request dice cómo va cada nota y reúne las ediciones propias que le faltan al servidor, según lo
// último que respondió. Si no caben todas, las demás van en la siguiente petición.
func (c *Client) request() (req api.SyncRequest, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken != nil {
		return req, c.broken
	}
	req.Notes = map[string]api.Update{}
	room := api.MaxOps
	for id, n := range c.notes {
		vector, ops := n.Vector(), n.unsent()
		ops = ops[:min(len(ops), room)]
		room -= len(ops)
		if len(ops) > 0 {
			vector[c.Author] = ops[0].Seq - 1 // las que se envían no se cuentan
		}
		req.Notes[id] = api.Update{Vector: vector, Ops: ops}
	}
	return req, nil
}

// unsent devuelve las ediciones propias que el servidor no tenía la última vez que respondió.
func (n *replica) unsent() []note.Op {
	first := slices.IndexFunc(n.pending, func(op note.Op) bool { return op.Seq > n.sent })
	if first < 0 {
		return []note.Op{}
	}
	return n.pending[first:]
}

// post envía la petición y espera la respuesta. El cerrojo está suelto: se puede seguir editando.
func (c *Client) post(ctx context.Context, req api.SyncRequest) (res api.SyncResponse, err error) {
	body, err := json.Marshal(req)
	if err != nil {
		return res, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "POST", c.url+"/v1/sync", bytes.NewReader(body))
	if err != nil {
		return res, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+c.Author) // todavía no hay sesiones
	answer, err := c.http.Do(r)
	if err != nil {
		return res, err
	}
	defer answer.Body.Close()
	data, err := io.ReadAll(answer.Body)
	if err != nil {
		return res, err
	}
	if answer.StatusCode != http.StatusOK {
		rejected := api.Error{Status: answer.StatusCode}
		json.Unmarshal(data, &rejected) // si no trae un código del contrato, queda el de HTTP
		return res, rejected
	}
	return res, json.Unmarshal(data, &res)
}

// receive incorpora una respuesta, y dice si queda más por enviar o por recibir. Si el servidor tiene
// las mismas ediciones propias que antes, es que ahora no puede con las demás: no se insiste.
func (c *Client) receive(res api.SyncResponse) (more bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var changes []record
	moved := false
	for id, r := range res.Notes {
		if r.Status != http.StatusOK {
			err = fmt.Errorf("en la nota %s, el servidor responde %d", id, r.Status)
		}
		if r.State == nil {
			continue
		}
		n := c.notes[id]
		if n == nil {
			n = &replica{} // una nota nueva
		}
		change := record{id, r.Snapshot, r.Ops, r.Vector[c.Author], max(n.confirmed, r.Confirmed)}
		if len(r.Ops) > 0 || r.Snapshot != nil || change.Sent != n.sent || change.Confirmed != n.confirmed {
			changes = append(changes, change)
			moved = moved || change.Sent != n.sent // menos que antes, si ha perdido su disco
		}
	}
	if failure := c.commit(changes...); failure != nil {
		return false, failure
	}
	more = res.More
	for _, n := range c.notes {
		more = more || moved && len(n.unsent()) > 0
	}
	return more, err
}
