package aji

import (
	"fmt"
	"reflect"
	"runtime/debug"
	"sync"
	"unsafe"
)

var (
	// registryMu guards registry and registrySeq.
	registryMu sync.RWMutex
	// registry maps function name → registeredFn.
	registry = map[string]registeredFn{}
	// registrySeq numbers registrations, so that a function registered under
	// several names maps to the last of them.
	registrySeq int
)

// registeredFn holds the reflected type information and function value for
// a registered burst function, and what Map uses to find it again.
type registeredFn struct {
	inputType  reflect.Type
	outputType reflect.Type
	fn         any // func(T)(U, error) stored as interface{}

	// value is the func value itself (the pointer a Go func value holds). It
	// identifies one function value, even among closures that share code.
	value unsafe.Pointer
	// code is fn's code pointer, which method values and closures created
	// from one function literal share. 0 for RegisterSimple, whose wrappers
	// all share one code pointer per input and output type; they are found
	// by value only.
	code uintptr
	seq  int
}

// funcValue returns the pointer a func value holds. Two func values are the
// same function value exactly when these are equal: a top-level function
// always yields the same one, and each closure or method value created at
// run time gets its own. reflect only exposes the code pointer, which those
// closures and method values share (see reflect.Value.Pointer).
func funcValue[T, U any](fn func(T) (U, error)) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&fn))
}

func newRegisteredFn[T, U any](fn func(T) (U, error)) registeredFn {
	return registeredFn{
		inputType:  reflect.TypeOf((*T)(nil)).Elem(),
		outputType: reflect.TypeOf((*U)(nil)).Elem(),
		fn:         fn,
		value:      funcValue(fn),
	}
}

// Register registers a function for use as a burst worker.
// Must be called before Map() or Setup(), typically from init() or main().
//
// fn must be of type func(T) (U, error) where T and U are JSON-serializable types.
// The name must be unique within the program; registering a name again
// replaces its function.
//
// Map, MapTolerant and Submit find fn's name from its code pointer, so fn
// should be a top-level function (or a method expression such as T.Method).
// Closures created from one function literal, and method values of one
// method, share a code pointer: Register panics if fn shares its code with a
// different function already registered under another name, because Map
// could not tell them apart and would run the wrong one on the workers.
// Registering the same top-level function under several names is allowed;
// Map uses the last of them. For a function without an error result, use
// RegisterSimple.
//
// Register panics rather than returning an error because registration
// mistakes are programming errors, found when the program starts, and the
// workers run the same registrations.
func Register[T, U any](name string, fn func(T) (U, error)) {
	if fn == nil {
		panic(fmt.Sprintf("aji: Register(%q): function is nil", name))
	}
	entry := newRegisteredFn(fn)
	entry.code = reflect.ValueOf(fn).Pointer()

	registryMu.Lock()
	defer registryMu.Unlock()
	for other, e := range registry {
		if other != name && e.code == entry.code && e.value != entry.value {
			panic(fmt.Sprintf("aji: Register(%q): this function shares its code with the function "+
				"registered as %q, so Map cannot tell them apart. Closures created from one function "+
				"literal, and method values of one method, share code; register a distinct "+
				"top-level function under each name", name, other))
		}
	}
	storeLocked(name, entry)
}

// RegisterSimple registers a function that does not return an error, and
// returns it wrapped as func(T) (U, error), returning (fn(item), nil). Pass
// the returned function, not fn, to Map, MapTolerant, Submit, PoolMap and
// PoolMapTolerant:
//
//	var greet = aji.RegisterSimple("greet", func(name string) string { return "hello " + name })
//
//	results, err := aji.Map(ctx, names, greet)
//
// Map finds the returned function by its value, so each RegisterSimple call
// has its own entry, even for functions with the same types. Call it once
// per name, from init() or a package-level var, so the workers register the
// same names.
func RegisterSimple[T, U any](name string, fn func(T) U) func(T) (U, error) {
	if fn == nil {
		panic(fmt.Sprintf("aji: RegisterSimple(%q): function is nil", name))
	}
	wrapped := func(item T) (U, error) { return fn(item), nil }
	registryMu.Lock()
	defer registryMu.Unlock()
	storeLocked(name, newRegisteredFn(wrapped))
	return wrapped
}

// storeLocked registers entry under name, replacing any earlier entry for
// that name. registryMu must be held.
func storeLocked(name string, entry registeredFn) {
	registrySeq++
	entry.seq = registrySeq
	registry[name] = entry
}

// lookupName finds the registered name for fn: first by func value, then by
// code pointer among functions registered with Register. When several names
// match (one function registered under several names), the last registered
// wins. Returns ("", false) if fn was not registered.
func lookupName[T, U any](fn func(T) (U, error)) (string, bool) {
	if fn == nil {
		return "", false
	}
	value := funcValue(fn)
	code := reflect.ValueOf(fn).Pointer()

	registryMu.RLock()
	defer registryMu.RUnlock()
	byValue, byCode := "", ""
	valueSeq, codeSeq := 0, 0
	for name, e := range registry {
		switch {
		case e.value == value:
			if e.seq > valueSeq {
				byValue, valueSeq = name, e.seq
			}
		case e.code != 0 && e.code == code:
			if e.seq > codeSeq {
				byCode, codeSeq = name, e.seq
			}
		}
	}
	if byValue != "" {
		return byValue, true
	}
	return byCode, byCode != ""
}

// lookupEntry returns the registeredFn for the given name.
func lookupEntry(name string) (registeredFn, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	e, ok := registry[name]
	return e, ok
}

// registeredFnName returns the registered name for fn, or an error if unregistered.
func registeredFnName[T, U any](fn func(T) (U, error)) (string, error) {
	name, ok := lookupName(fn)
	if !ok {
		return "", fmt.Errorf("aji: function not registered; register it with aji.Register before calling Map(), " +
			"or pass the function aji.RegisterSimple returned")
	}
	return name, nil
}

// callRegistered invokes entry.fn on item via reflection.
// item must be assignable to entry.inputType.
//
// A panic in entry.fn, or in converting item, is recovered and returned as the
// error "panic: <value>"; the stack trace goes to workerLog.
func callRegistered(entry registeredFn, item any) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(workerLog, "aji: panic in registered function: %v\n%s", r, debug.Stack())
			result, err = nil, fmt.Errorf("panic: %v", r)
		}
	}()
	fnVal := reflect.ValueOf(entry.fn)
	itemVal := reflect.ValueOf(item)
	if itemVal.Type() != entry.inputType {
		itemVal = itemVal.Convert(entry.inputType)
	}
	out := fnVal.Call([]reflect.Value{itemVal})
	// out[0] is U, out[1] is error
	if !out[1].IsNil() {
		return nil, out[1].Interface().(error)
	}
	return out[0].Interface(), nil
}
