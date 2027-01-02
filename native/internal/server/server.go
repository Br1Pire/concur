// Package server es lo que hace un servidor: recibe las ediciones de cada dispositivo, las guarda
// y le da lo que le falta (secciones 5 y 5.1 del contrato 2.0).
package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"

	"concur/internal/api"
	"concur/internal/store"
)

// Server responde las peticiones de los clientes.
type Server struct {
	http.Handler
	store    *store.Store
	log      *slog.Logger
	maxReply int // cuánto cabe en una respuesta, contando operaciones y caracteres
}

// New prepara un servidor que guarda sus notas en s y forma parte de cluster.
func New(s *store.Store, cluster api.Cluster, log *slog.Logger) *Server {
	mux := http.NewServeMux()
	srv := &Server{
		Handler:  alwaysAnswer(mux, log),
		store:    s,
		log:      log,
		maxReply: 10000, // alrededor de 1 MB
	}
	mux.HandleFunc("POST /v1/sync", srv.sync)
	mux.HandleFunc("GET /v1/cluster", func(w http.ResponseWriter, r *http.Request) {
		respond(w, r, http.StatusOK, cluster)
	})
	return srv
}

// minGzip es desde qué tamaño se comprime una respuesta. Una más corta ya cabe en un paquete.
const minGzip = 1024

// respond escribe una respuesta en JSON, comprimida si es larga y el cliente lo admite. Go y los
// navegadores lo piden y la descomprimen solos.
func respond(w http.ResponseWriter, r *http.Request, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json")
	if len(data) >= minGzip && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		data = compress(data)
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.WriteHeader(status)
	w.Write(data)
}

// compressors guarda los compresores para la siguiente respuesta. Crear uno cuesta mucho más que
// usarlo: haciendo uno cada vez, comprimir duplicaba la CPU del servidor.
var compressors = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}

func compress(data []byte) []byte {
	z := compressors.Get().(*gzip.Writer)
	defer compressors.Put(z)
	var out bytes.Buffer
	z.Reset(&out)
	z.Write(data)
	z.Close()
	return out.Bytes()
}

// reject responde que la petición entera no ha salido bien, y por qué.
func reject(w http.ResponseWriter, r *http.Request, status int, code string) {
	respond(w, r, status, api.Error{Code: code})
}

// alwaysAnswer hace que también haya respuesta si el programa falla por dentro. Por sí solo, Go
// cortaría la conexión, y un navegador volvería a enviar la petición hasta diez veces.
func alwaysAnswer(h http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if failure := recover(); failure != nil {
				log.Info("panic", "path", r.URL.Path, "error", fmt.Sprint(failure), "stack", string(debug.Stack()))
				reject(w, r, http.StatusInternalServerError, "internal")
			}
		}()
		h.ServeHTTP(w, r)
	})
}
