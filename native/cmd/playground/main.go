//go:build !js

// El programa playground sirve una página de prueba que lleva el núcleo dentro, con dos
// réplicas de una nota. No es el cliente web: solo es para ver que funciona en un navegador.
package main

import (
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed index.html
var page []byte

func main() {
	wasm, err := compile()
	if err != nil {
		log.Fatal(err)
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		log.Fatal(err)
	}
	// El código que une JavaScript con Go viene con el compilador.
	glue, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(goroot)), "lib/wasm/wasm_exec.js"))
	if err != nil {
		log.Fatal(err)
	}
	serve("/{$}", "text/html; charset=utf-8", page)
	serve("/wasm_exec.js", "text/javascript", glue)
	serve("/note.wasm", "application/wasm", wasm)
	fmt.Println("Página de prueba en http://localhost:8090")
	log.Fatal(http.ListenAndServe("localhost:8090", nil))
}

// compile compila este mismo paquete para el navegador, donde su main es el de wasm.go.
func compile() ([]byte, error) {
	dir, err := os.MkdirTemp("", "playground")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "note.wasm")
	build := exec.Command("go", "build", "-o", out, "concur/cmd/playground")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
}

func serve(path, contentType string, body []byte) {
	http.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Write(body)
	})
}
