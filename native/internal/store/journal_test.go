package store

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func openJournal(t *testing.T, dir string) *Journal {
	t.Helper()
	j, err := OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	return j
}

// records lee el diario como lo haría otro proceso después.
func records(t *testing.T, j *Journal) []string {
	t.Helper()
	found, err := j.Load()
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, r := range found {
		list = append(list, string(r))
	}
	return list
}

func TestJournal(t *testing.T) {
	dir := t.TempDir() + "/nuevo"
	j := openJournal(t, dir)
	if got := records(t, j); got != nil {
		t.Errorf("uno nuevo tiene %v", got)
	}
	for _, step := range []struct {
		do   func() error
		want []string
	}{
		{func() error { return j.Append([]byte(`1`), []byte(`{"a":2}`)) }, []string{`1`, `{"a":2}`}},
		{func() error { return j.Append([]byte(`3`)) }, []string{`1`, `{"a":2}`, `3`}},
		{func() error { return j.Replace([]byte(`4`), []byte(`5`)) }, []string{`4`, `5`}},
		{func() error { return j.Append([]byte(`6`)) }, []string{`4`, `5`, `6`}},
	} {
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenJournal(dir); !errors.Is(err, syscall.EWOULDBLOCK) {
			t.Errorf("mientras está abierto: %v", err)
		}
		j.Close()
		j = openJournal(t, dir)
		if got := records(t, j); !slices.Equal(got, step.want) {
			t.Errorf("hay %v, y tenía que haber %v", got, step.want)
		}
	}
}

func TestAJournalCutAnywhere(t *testing.T) {
	j := openJournal(t, t.TempDir())
	if err := j.Append([]byte(`"uno"`), []byte(`"dos"`)); err != nil {
		t.Fatal(err)
	}
	whole := get(t, j.path)
	for size := range len(whole) + 1 {
		put(t, j.path, whole[:size])
		want := []string{`"uno"`, `"dos"`}[:bytes.Count(whole[:size], []byte("\n"))]
		if got := records(t, j); !slices.Equal(got, want) {
			t.Fatalf("con %d bytes hay %v", size, got)
		}
		if err := j.Append([]byte(`"tres"`)); err != nil {
			t.Fatal(err)
		}
		if got := records(t, j); !slices.Equal(got, append(want, `"tres"`)) {
			t.Fatalf("con %d bytes, después de añadir otro hay %v", size, got)
		}
	}
	put(t, j.path, bytes.Replace(whole, []byte("uno"), []byte("una"), 1))
	if _, err := j.Load(); err == nil || !strings.Contains(err.Error(), "la línea 1 está dañada") {
		t.Errorf("con una letra cambiada: %v", err)
	}
}

func TestAJournalSaysWhenTheDiskFails(t *testing.T) {
	j := openJournal(t, t.TempDir())
	if err := j.Append([]byte(`1`)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/full", j.path+".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := j.Replace([]byte(`2`)); !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("sin sitio, Replace da %v", err)
	}
	if got := records(t, j); !slices.Equal(got, []string{`1`}) {
		t.Errorf("no cabía lo nuevo, y queda %v", got)
	}
	os.Remove(j.path)
	if err := os.Symlink("/dev/full", j.path); err != nil {
		t.Fatal(err)
	}
	if err := j.Append([]byte(`3`)); !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("sin sitio, Append da %v", err)
	}
}
