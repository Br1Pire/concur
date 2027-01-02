package client

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// Historias al azar: tres dispositivos editan unas pocas notas mientras la red pierde, repite y
// retrasa peticiones, los dispositivos se apagan, no siempre consiguen guardar, y el servidor cae y
// vuelve, a veces sin su disco. Al final todos tienen lo mismo, y no falta ni sobra un carácter.
func TestRandomHistories(t *testing.T) {
	var events [8]atomic.Int64
	t.Run("seed", func(t *testing.T) {
		for seed := range 30 {
			t.Run(strconv.Itoa(seed), func(t *testing.T) {
				t.Parallel()
				randomHistory(t, rand.New(rand.NewPCG(uint64(seed), 5)), &events)
			})
		}
	})
	for i := range events {
		if events[i].Load() < 50 {
			t.Errorf("el suceso %d solo ha pasado %d veces: se prueba poco", i, events[i].Load())
		}
	}
}

func randomHistory(t *testing.T, rng *rand.Rand, events *[8]atomic.Int64) {
	n := newNode(t)
	links := []*link{{node: n}, {node: n}, {node: n}}
	var devices []*device
	for i, l := range links {
		d := newDevice(t, l)
		// Con los ids fijos, una semilla repite siempre la misma historia.
		d.Author = fmt.Sprintf("alice/%016x", i)
		d.commit(record{Note: fmt.Sprintf("alice/%016x", 0xa+i)})
		d.compact()
		d.minJournal = 500
		devices = append(devices, d)
	}
	var written []string      // cada cosa que se ha escrito de una vez
	erased := map[rune]bool{} // los caracteres que se han borrado
	next := rune(0x20000)     // cada carácter es distinto, para poder seguirlo
	for range 400 {
		i := rng.IntN(len(devices))
		d, l := devices[i], links[i]
		switch p := rng.IntN(100); {
		case p < 45: // edita
			ids := d.Notes()
			if len(ids) == 0 {
				continue
			}
			id := ids[rng.IntN(len(ids))]
			text := []rune(d.text(id))
			if len(text) > 0 && rng.IntN(4) == 0 {
				i := rng.IntN(len(text))
				d.delete(id, i, 1)
				erased[text[i]] = true
				events[0].Add(1)
				continue
			}
			var added []rune
			for range 1 + rng.IntN(4) {
				added = append(added, next)
				next++
			}
			d.insert(id, rng.IntN(len(text)+1), string(added))
			written = append(written, string(added))
			events[1].Add(1)
		case p < 85: // sincroniza, y la red hace lo que quiere
			faults := []string{"", "", "sin red", "se pierde la respuesta", "llega dos veces", "llega otra copia más tarde"}
			l.fault = faults[rng.IntN(len(faults))]
			d.Sync(t.Context())
			l.fault = ""
			events[2].Add(1)
		case p < 90: // llega una petición de hace rato
			if l.late != nil && n.server != nil {
				l.late()
				events[3].Add(1)
			}
		case p < 94: // se apaga el dispositivo
			d.open()
			d.minJournal = 500
			events[4].Add(1)
		case p < 96: // no puede guardar, y se apaga
			d.storage = &full{Memory: d.memory, partial: rng.IntN(3)}
			if ids := d.Notes(); len(ids) > 0 && rng.IntN(2) == 0 {
				// Puede que llegara a guardarse, aunque diera un error. Con que se sepa después, basta.
				id := ids[rng.IntN(len(ids))]
				if err := d.Insert(id, 0, string(next)); err == nil {
					t.Fatal("dice que ha guardado, y no cabía")
				}
				d.open()
				if strings.ContainsRune(d.text(id), next) {
					written = append(written, string(next))
				}
				next++
			} else {
				d.Sync(t.Context())
				d.open()
			}
			d.minJournal = 500
			events[5].Add(1)
		default: // cae el servidor, o vuelve
			if n.server != nil {
				n.stop()
				events[6].Add(1)
			} else {
				if rng.IntN(2) == 0 {
					n.dir = t.TempDir() // ha perdido el disco
					events[7].Add(1)
				}
				n.start()
			}
		}
	}

	if n.server == nil {
		n.start()
	}
	for range 3 {
		for _, d := range devices {
			d.sync()
		}
	}
	var all string
	for _, id := range devices[0].Notes() {
		kept, err := n.store.Note(id)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(kept.Snapshot())
		for i, d := range devices {
			if got, _ := json.Marshal(d.notes[id].Snapshot()); string(got) != string(want) {
				t.Fatalf("en la nota %s, el servidor tiene\n%s\ny el dispositivo %d\n%s", id, want, i, got)
			}
		}
		all += kept.Text()
	}
	for _, added := range written {
		last := -1
		for _, char := range added {
			at := strings.IndexRune(all, char)
			if count := strings.Count(all, string(char)); (count != 1) != erased[char] || count > 1 {
				t.Fatalf("el carácter %x aparece %d veces (borrado: %v)", char, count, erased[char])
			}
			if at >= 0 && at < last {
				t.Fatalf("lo que se escribió seguido, %x, ha quedado en otro orden", []rune(added))
			}
			last = max(last, at)
		}
		all = strings.Map(func(r rune) rune {
			if strings.ContainsRune(added, r) {
				return -1
			}
			return r
		}, all)
	}
	if all != "" {
		t.Fatalf("sobran caracteres que nadie ha escrito: %x", []rune(all))
	}
	if ids := devices[0].Notes(); !slices.Equal(ids, devices[1].Notes()) || len(ids) != 3 {
		t.Fatal(fmt.Sprint("no todos tienen las mismas notas: ", ids, devices[1].Notes()))
	}
}
