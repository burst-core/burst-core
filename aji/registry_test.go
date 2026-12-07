package aji

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// panicValue runs f and returns what it panicked with, and whether it did.
func panicValue(f func()) (msg string, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			msg, panicked = fmt.Sprint(r), true
		}
	}()
	f()
	return "", false
}

// mustName returns fn's registered name, failing the test if there is none.
func mustName[T, U any](t *testing.T, fn func(T) (U, error)) string {
	t.Helper()
	name, err := registeredFnName(fn)
	if err != nil {
		t.Fatalf("registeredFnName: %v", err)
	}
	return name
}

// TestRegisterSimple_returnsMappableFunc: the function RegisterSimple returns
// is the one to pass to Map, and it is found under the name it was
// registered with (#85).
func TestRegisterSimple_returnsMappableFunc(t *testing.T) {
	greet := RegisterSimple("simpleGreet", func(x string) string { return "hello " + x })
	if got := mustName(t, greet); got != "simpleGreet" {
		t.Errorf("registered name = %q, want simpleGreet", got)
	}
	got, err := greet("world")
	if err != nil || got != "hello world" {
		t.Errorf(`greet("world") = %q, %v; want "hello world", nil`, got, err)
	}
}

// TestRegisterSimple_sameTypesDistinctNames: RegisterSimple wrappers with the
// same input and output types share a code pointer, but each returned
// function maps to its own name, not to the last one registered (#85).
func TestRegisterSimple_sameTypesDistinctNames(t *testing.T) {
	upper := RegisterSimple("simpleUpper", strings.ToUpper)
	lower := RegisterSimple("simpleLower", strings.ToLower)
	if got := mustName(t, upper); got != "simpleUpper" {
		t.Errorf("upper is registered as %q, want simpleUpper", got)
	}
	if got := mustName(t, lower); got != "simpleLower" {
		t.Errorf("lower is registered as %q, want simpleLower", got)
	}
	// The worker side looks the name up and must run the matching function.
	for name, want := range map[string]string{"simpleUpper": "ABC", "simpleLower": "abc"} {
		entry, ok := lookupEntry(name)
		if !ok {
			t.Fatalf("lookupEntry(%q) found nothing", name)
		}
		got, err := callRegistered(entry, "aBc")
		if err != nil || got != want {
			t.Errorf("%s(aBc) = %v, %v; want %q", name, got, err, want)
		}
	}
}

// TestRegisterSimple_passesMapRegistrationCheck: Map, MapTolerant and Submit
// accept the RegisterSimple function. Empty items stop each of them right
// after the registration check, before the config or AWS.
func TestRegisterSimple_passesMapRegistrationCheck(t *testing.T) {
	emptyHome(t) // reading the config would fail
	strlen := RegisterSimple("simpleLen", func(s string) int { return len(s) })
	ctx := context.Background()
	if _, err := Map(ctx, []string{}, strlen); err != nil {
		t.Errorf("Map: %v", err)
	}
	if _, err := MapTolerant(ctx, []string{}, strlen); err != nil {
		t.Errorf("MapTolerant: %v", err)
	}
	if _, err := Submit(ctx, &DetachedSession{}, []string{}, strlen); !errors.Is(err, errNothingToSubmit) {
		t.Errorf("Submit: %v, want errNothingToSubmit", err)
	}
}

// registryTimes returns a closure from one function literal. It is not
// inlined, because each inlined copy would get its own closure code.
//
//go:noinline
func registryTimes(k int) func(int) (int, error) {
	return func(x int) (int, error) { return k * x, nil }
}

// TestRegister_closuresFromOneLiteralPanic: closures created from one
// function literal share a code pointer, so Map could not tell them apart.
// Registering a second one under another name panics, naming both (#85).
func TestRegister_closuresFromOneLiteralPanic(t *testing.T) {
	times := registryTimes
	Register("closureTimes2", times(2))
	msg, panicked := panicValue(func() { Register("closureTimes3", times(3)) })
	if !panicked {
		t.Fatal("registering a second closure from the same literal did not panic")
	}
	for _, want := range []string{`"closureTimes3"`, `"closureTimes2"`, "top-level function"} {
		if !strings.Contains(msg, want) {
			t.Errorf("panic %q does not mention %s", msg, want)
		}
	}
	if _, ok := lookupEntry("closureTimes3"); ok {
		t.Error("the rejected function was registered anyway")
	}
	if got := mustName(t, times(2)); got != "closureTimes2" {
		t.Errorf("after the panic, the first closure maps to %q, want closureTimes2", got)
	}
}

type registryAdder struct{ n int }

func (a registryAdder) add(x int) (int, error) { return x + a.n, nil }

// TestRegister_methodValuesPanic: method values of one method share a code
// pointer, so the second registration under another name panics. A single
// one is still found from a fresh method value, as before (#85).
func TestRegister_methodValuesPanic(t *testing.T) {
	Register("methodAdd1", registryAdder{1}.add)
	if _, panicked := panicValue(func() { Register("methodAdd2", registryAdder{2}.add) }); !panicked {
		t.Fatal("registering a second method value of the same method did not panic")
	}
	if got := mustName(t, registryAdder{1}.add); got != "methodAdd1" {
		t.Errorf("method value maps to %q, want methodAdd1", got)
	}
}

func registryTopA(x int) (int, error) { return x, nil }
func registryTopB(x int) (int, error) { return -x, nil }

// TestRegister_topLevelFunctionsUnchanged: distinct top-level functions,
// registering a name again, and one top-level function under two names all
// work as before; the last name registered for a function is the one Map
// uses.
func TestRegister_topLevelFunctionsUnchanged(t *testing.T) {
	for _, f := range []func(){
		func() { Register("topA", registryTopA) },
		func() { Register("topB", registryTopB) },
		func() { Register("topA", registryTopA) },
		func() { Register("topAlias", registryTopA) },
	} {
		if msg, panicked := panicValue(f); panicked {
			t.Fatalf("Register panicked: %s", msg)
		}
	}
	if got := mustName(t, registryTopA); got != "topAlias" {
		t.Errorf("registryTopA maps to %q, want topAlias (the last name registered)", got)
	}
	if got := mustName(t, registryTopB); got != "topB" {
		t.Errorf("registryTopB maps to %q, want topB", got)
	}
}

// TestRegister_replacedFunctionIsUnregistered: when a name is registered
// again with another function, the old function no longer maps to it, so
// Map cannot send it to workers that would run the new one.
func TestRegister_replacedFunctionIsUnregistered(t *testing.T) {
	first := func(x int) (int, error) { return x + 100, nil }
	second := func(x int) (int, error) { return x + 200, nil }
	Register("replaced", first)
	Register("replaced", second)
	if name, err := registeredFnName(first); err == nil {
		t.Errorf("the replaced function still maps to %q", name)
	}
	if got := mustName(t, second); got != "replaced" {
		t.Errorf("the new function maps to %q, want replaced", got)
	}
}

// TestRegister_nilPanics: a nil function is a programming error that would
// otherwise surface on the workers.
func TestRegister_nilPanics(t *testing.T) {
	if _, panicked := panicValue(func() { Register[int, int]("nilFn", nil) }); !panicked {
		t.Error("Register with a nil function did not panic")
	}
	if _, panicked := panicValue(func() { RegisterSimple[int, int]("nilSimple", nil) }); !panicked {
		t.Error("RegisterSimple with a nil function did not panic")
	}
}

// TestRegisteredFnName_unregisteredHint: the error says how to register.
func TestRegisteredFnName_unregisteredHint(t *testing.T) {
	_, err := registeredFnName(func(x int8) (int8, error) { return x, nil })
	if err == nil {
		t.Fatal("expected an error for an unregistered function")
	}
	for _, want := range []string{"aji.Register", "aji.RegisterSimple returned"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
