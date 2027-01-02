package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"concur/internal/client"
)

// workload es una carga: muchos dispositivos en un solo proceso, cada uno con su réplica y su
// conexión, escriben durante un rato.
type workload struct {
	Clients int           `json:"clients"`
	Notes   int           `json:"notes"` // se reparten por turnos entre los dispositivos
	Rate    float64       `json:"rate"`  // ediciones por segundo de cada dispositivo
	Hot     bool          `json:"hot"`   // todos escriben en el mismo sitio, al principio de la nota
	Seed    uint64        `json:"seed"`  // de qué edita cada uno; los ids son siempre nuevos
	length  time.Duration // cuánto tiempo escriben
	settle  time.Duration // cuánto se espera al final a que todos tengan lo mismo
}

// result es lo que se ha medido y lo que se ha comprobado.
type result struct {
	workload
	Seconds     float64            `json:"seconds"`
	Edits       int                `json:"edits"`
	Syncs       int                `json:"syncs"`
	FailedSyncs int                `json:"failed_syncs"`
	SentMs      map[string]float64 `json:"sent_ms"`     // desde la edición hasta saber que el servidor la tiene
	ConvergeMs  float64            `json:"converge_ms"` // desde la última edición hasta que todos tienen lo mismo
	Converged   bool               `json:"converged"`
	Lost        int                `json:"lost"`  // caracteres que faltan
	Extra       int                `json:"extra"` // los repetidos, los que reaparecen y los que nadie ha escrito
}

func load(user, url string, args []string) error {
	var w workload
	flags := flag.NewFlagSet("load", flag.ExitOnError)
	flags.IntVar(&w.Clients, "clients", 5, "dispositivos")
	flags.IntVar(&w.Notes, "notes", 1, "notas; con 1, todos editan la misma")
	flags.Float64Var(&w.Rate, "rate", 5, "ediciones por segundo de cada dispositivo")
	flags.BoolVar(&w.Hot, "hot", false, "todos escriben en el mismo sitio, al principio de la nota")
	flags.Uint64Var(&w.Seed, "seed", 1, "semilla de las ediciones")
	flags.DurationVar(&w.length, "for", 10*time.Second, "cuánto tiempo escriben")
	flags.DurationVar(&w.settle, "settle", 30*time.Second, "cuánto se espera al final a que todos tengan lo mismo")
	flags.Parse(args)
	r, err := w.run(user, url)
	if err != nil {
		return err
	}
	out, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	if !r.Converged || r.Lost > 0 || r.Extra > 0 {
		return errors.New("no todos han acabado con lo que se ha escrito")
	}
	return nil
}

func (w workload) run(user, url string) (r result, err error) {
	if w.Clients < 1 || w.Notes < 1 || w.Rate <= 0 || w.Rate > 1000 {
		return r, errors.New("hace falta algún dispositivo, alguna nota y entre 0 y 1000 ediciones por segundo")
	}
	devices := make([]*writer, w.Clients+2)
	for i := range devices {
		if devices[i], err = newWriter(user, url, w, i); err != nil {
			return r, err
		}
	}
	writers, first, last := devices[:w.Clients], devices[w.Clients], devices[w.Clients+1]

	// first crea las notas y escribe un carácter en cada una, para que a los demás les lleguen.
	notes := make([]string, w.Notes)
	for i := range notes {
		if notes[i], err = first.New(); err != nil {
			return r, err
		}
		first.note = notes[i]
		first.edit(w.Hot)
	}
	if err := syncAll(first.Client); err != nil {
		return r, err
	}
	for i, d := range writers {
		d.note = notes[i%w.Notes]
		if err := syncAll(d.Client); err != nil {
			return r, err
		}
	}

	ctx, stop := context.WithCancel(context.Background())
	var syncing, writing sync.WaitGroup
	for _, d := range writers {
		syncing.Go(func() { d.Run(ctx, d.synced) })
		writing.Go(func() { d.write(w) })
	}
	writing.Wait()
	finished := time.Now()
	for !converged(writers, notes) && time.Since(finished) < w.settle {
		time.Sleep(10 * time.Millisecond)
	}
	r.ConvergeMs = ms(time.Since(finished))
	stop()
	syncing.Wait()

	// last no ha participado: recibe lo que tiene el servidor. Si está caído, lo espera.
	for err = syncAll(last.Client); err != nil && time.Since(finished) < w.settle; err = syncAll(last.Client) {
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		return r, err
	}
	r.workload, r.Seconds = w, w.length.Seconds()
	r.Converged = converged(writers, notes) && last.texts(notes) == writers[0].texts(notes)
	r.Lost, r.Extra = check(devices, last.texts(notes))
	var sent []time.Duration
	for _, d := range writers {
		r.Edits += len(d.made)
		r.Syncs += d.syncs
		r.FailedSyncs += d.failed
		sent = append(sent, d.sent...)
	}
	r.SentMs = percentiles(sent)
	return r, nil
}

// writer es uno de los dispositivos.
type writer struct {
	*client.Client
	note       string
	rng        *rand.Rand
	next, step rune // cada carácter que se escribe es distinto, para poder seguirlo

	mu              sync.Mutex
	made            []time.Time     // cuándo hizo cada edición
	sent            []time.Duration // cuánto tardó en saber que el servidor la tiene
	written, erased []rune
	syncs, failed   int
}

func newWriter(user, url string, w workload, i int) (*writer, error) {
	c, err := client.Open(&client.Memory{}, user, url, &http.Client{Transport: &http.Transport{}})
	rng := rand.New(rand.NewPCG(w.Seed, uint64(i)))
	return &writer{Client: c, rng: rng, next: 0x20000 + rune(i), step: rune(w.Clients + 2)}, err
}

// write edita a su ritmo mientras dura la carga. No espera al servidor, porque editar es cosa del
// dispositivo.
func (d *writer) write(w workload) {
	end := time.After(w.length)
	period := time.Duration(float64(time.Second) / w.Rate)
	time.Sleep(time.Duration(d.rng.Int64N(int64(period)))) // para que no editen todos a la vez
	tick := time.NewTicker(period)
	defer tick.Stop()
	for {
		select {
		case <-end:
			return
		case <-tick.C:
			d.edit(w.Hot)
		}
	}
}

// edit escribe un carácter o, una de cada diez veces, borra uno. Si entre mirar el texto y editarlo
// llega el borrado de otro, puede que la posición ya no exista, y entonces no hay edición.
func (d *writer) edit(hot bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	length := utf8.RuneCountInString(d.texts([]string{d.note}))
	if length > 0 && d.rng.IntN(10) == 0 {
		char, err := d.Delete(d.note, d.rng.IntN(length), 1)
		if err != nil {
			return
		}
		d.erased = append(d.erased, []rune(char)...)
	} else {
		i := 0
		if !hot {
			i = d.rng.IntN(length + 1)
		}
		if err := d.Insert(d.note, i, string(d.next)); err != nil {
			return
		}
		d.written = append(d.written, d.next)
		d.next += d.step
	}
	d.made = append(d.made, now)
}

// synced se llama después de cada intento de sincronizar, y mide las ediciones que han llegado.
func (d *writer) synced(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.syncs++
	if err != nil {
		d.failed++
	}
	p, _ := d.Progress(d.note)
	for len(d.sent) < p.Sent+p.Confirmed {
		d.sent = append(d.sent, time.Since(d.made[len(d.sent)]))
	}
}

func (d *writer) texts(notes []string) string {
	var all strings.Builder
	for _, id := range notes {
		text, _ := d.Text(id)
		all.WriteString(text)
	}
	return all.String()
}

// converged dice si todos han enviado lo suyo y tienen los mismos textos.
func converged(writers []*writer, notes []string) bool {
	return !slices.ContainsFunc(writers, func(d *writer) bool {
		p, err := d.Progress(d.note)
		return err != nil || p.OnDevice > 0 || d.texts(notes) != writers[0].texts(notes)
	})
}

// check compara lo que se ha escrito y no se ha borrado con el texto que ha quedado. De cada
// carácter tiene que haber uno.
func check(devices []*writer, text string) (lost, extra int) {
	want, have := map[rune]int{}, map[rune]int{}
	for _, d := range devices {
		for _, char := range d.written {
			want[char] = 1
		}
	}
	for _, d := range devices {
		for _, char := range d.erased {
			delete(want, char)
		}
	}
	for _, char := range text {
		have[char]++
	}
	for char := range want {
		lost += max(0, want[char]-have[char])
	}
	for char := range have {
		extra += max(0, have[char]-want[char])
	}
	return lost, extra
}

func percentiles(all []time.Duration) map[string]float64 {
	if len(all) == 0 {
		return nil
	}
	slices.Sort(all)
	at := func(p float64) float64 { return ms(all[int(p*float64(len(all)-1))]) }
	return map[string]float64{"p50": at(0.50), "p95": at(0.95), "p99": at(0.99), "max": at(1)}
}

func ms(d time.Duration) float64 { return float64(d.Round(100*time.Microsecond).Microseconds()) / 1000 }
