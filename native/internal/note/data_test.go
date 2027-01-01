package note

import "testing"

// Otro dispositivo del mismo usuario es otro autor.
const alicePhone = "alice/d004000000000000"

func (d device) set(name string, value Value) Op {
	d.t.Helper()
	op, err := d.Set(d.author, name, value)
	if err != nil {
		d.t.Fatal(err)
	}
	return op
}

func (d device) hasRole(user, want string) {
	d.t.Helper()
	if got := d.Role(user); got != want {
		d.t.Errorf("%s tiene el rol %q, y se esperaba %q", user, got, want)
	}
}

func TestRoles(t *testing.T) {
	a := newDevice(t, alice)
	a.hasRole("alice", "owner") // por el id de la nota, sin ninguna operación
	a.hasRole("bob", "")
	a.set("member/bob", `"editor"`)
	a.set("member/carol", `"reader"`)
	a.hasRole("bob", "editor")
	a.hasRole("carol", "reader")
	a.set("member/bob", `"reader"`)
	a.set("member/carol", "null")
	a.hasRole("bob", "reader")
	a.hasRole("carol", "")
}

func TestTrash(t *testing.T) {
	a := newDevice(t, alice)
	for _, step := range []struct {
		value Value
		want  bool
	}{{"", false}, {"true", true}, {"false", false}} {
		if step.value != "" {
			a.set("trash", step.value)
		}
		if a.InTrash() != step.want {
			t.Errorf("con trash = %q, en la papelera: %v", step.value, a.InTrash())
		}
	}
}

func TestGreatestIDWinsInAnyOrder(t *testing.T) {
	laptop, phone := newDevice(t, alice), newDevice(t, alicePhone)
	first := laptop.set("member/bob", `"editor"`)
	phone.receive(first)
	// Alice cambia lo mismo en sus dos dispositivos, sin conexión.
	fromLaptop, fromPhone := laptop.set("member/bob", `"reader"`), phone.set("member/bob", "null")
	laptop.receive(fromPhone)
	phone.receive(fromLaptop)
	// Las dos son la segunda operación; empatan en el contador y decide el autor.
	laptop.hasRole("bob", "")
	phone.hasRole("bob", "")
	// Quien ya ha visto las dos escribe con un id mayor, así que lo suyo queda.
	phone.receive(laptop.set("member/bob", `"editor"`))
	phone.hasRole("bob", "editor")
}

func TestInvalidData(t *testing.T) {
	a := newDevice(t, alice)
	for _, bad := range []struct {
		name  string
		value Value
	}{
		{"member/alice", `"reader"`}, // la dueña
		{"member/alice", "null"},
		{"member/bob", `"owner"`},
		{"member/bob", "true"},
		{"member/bob", ""},
		{"member/Bob", `"editor"`},
		{"member/", `"editor"`},
		{"member", `"editor"`},
		{"trash", "null"},
		{"trash", `"true"`},
		{"title", `"Compras"`},
		{"", "true"},
	} {
		if op, err := a.Set(alice, bad.name, bad.value); err == nil {
			t.Errorf("se admite %+v", op)
		}
	}
	if len(a.Vector()) > 0 {
		t.Errorf("vector %v", a.Vector())
	}
}

// Una versión más nueva puede tener datos que esta no conoce. Se guardan igual, y lo que
// escriba después ese autor se sigue aceptando.
func TestDataFromANewerVersionIsKept(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	color := Op{ID: ID{1, alice}, Seq: 1, Set: "color", Value: `"#ffcc00"`}
	if a.Validate(color) == nil {
		t.Error("esta versión da por buena una edición con un dato que no conoce")
	}
	next := Op{ID: ID{2, alice}, Seq: 2, Char: "x"}
	if r := b.receive(color, next); r != Applied {
		t.Errorf("resultado %q", r)
	}
	b.reads("x")
	if got := b.meta["color"].Value; got != color.Value {
		t.Errorf("se guarda %s", got)
	}
}
