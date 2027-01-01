package server

import (
	"io"
	"log/slog"

	"concur/internal/api"
	"concur/internal/note"
	"concur/internal/store"
)

// NewLog prepara el log de un servidor: una línea JSON por evento, con quién la escribe. El id de
// cada operación, contador@autor, sirve de id de traza: buscándolo en los logs sale el camino de
// esa edición. Aquí no va nunca el texto de una nota ni una sesión.
func NewLog(w io.Writer, node store.Node) *slog.Logger {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		switch a.Key {
		case slog.TimeKey:
			a.Value = slog.StringValue(a.Value.Time().UTC().Format("2006-01-02T15:04:05.000000Z07:00"))
		case slog.MessageKey:
			a.Key = "event"
		case slog.LevelKey:
			return slog.Attr{}
		}
		return a
	}})
	return slog.New(h).With("node", node.ID, "incarnation", node.Incarnation)
}

// logSync anota qué ha pasado con una nota en una sincronización. Si no se ha movido nada no lo
// anota, porque cada cliente pregunta dos veces por segundo.
func (s *Server) logSync(client, id string, received []note.Op, result api.Result) {
	event := s.log.With("client", client, "note", id, "status", result.Status, "received", ids(received))
	switch {
	case result.State == nil:
		event.Info("client_sync")
	case result.Snapshot != nil:
		event.Info("client_sync", "snapshot", result.Vector)
	case len(received) > 0 || len(result.Ops) > 0:
		event.Info("client_sync", "sent", ids(result.Ops))
	}
}

func ids(ops []note.Op) []string {
	list := []string{}
	for _, op := range ops {
		list = append(list, op.ID.String())
	}
	return list
}
