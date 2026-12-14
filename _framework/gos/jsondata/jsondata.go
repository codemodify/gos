package jsondata

import (
	"bytes"
	"encoding/json"
	"fmt"

	"gos-build/gos/stop"
)

// JSON reads and writes JSON. It stops the script on a failure: use Go's
// encoding/json to handle it yourself.
type JSON interface {
	// Parse reads JSON of any shape, and keeps the order of its names.
	Parse(text string) Value
	// ParseInto reads JSON into a pointer to your own type.
	ParseInto(text string, target any)
	// Format returns value as indented JSON.
	Format(value any) string
}

type jsonData struct{}

func NewJSON() JSON {
	return &jsonData{}
}

func (thisRef *jsonData) Parse(text string) Value {
	data, err := parse([]byte(text))
	stop.IfErr(err)
	return Value{data}
}

func (thisRef *jsonData) ParseInto(text string, target any) {
	stop.IfErr(json.Unmarshal([]byte(text), target))
}

func (thisRef *jsonData) Format(value any) string {
	data, err := encode(value, "  ")
	stop.IfErr(err)
	return string(data)
}

// Value is a piece of JSON. Asking it for what it isn't stops the script.
type Value struct {
	data any
}

// Get follows names and list positions: Get("users", 0, "name").
func (thisRef Value) Get(path ...any) Value {
	value, problem := thisRef.find(path)
	if problem != "" {
		stop.Script(1, problem)
	}
	return value
}

// Set changes or adds a name of an object, or changes an item of a list:
// config.Get("server").Set("port", 8080).
func (thisRef Value) Set(key any, value any) {
	encoded, err := encode(value, "")
	stop.IfErr(err)
	data, err := parse(encoded)
	stop.IfErr(err)

	switch key := key.(type) {
	case string:
		target, ok := thisRef.data.(*object)
		if !ok {
			expected[any](thisRef, "an object")
		}
		target.set(key, data)
	case int:
		list, ok := thisRef.data.([]any)
		if !ok {
			expected[any](thisRef, "a list")
		}
		if key < 0 || key >= len(list) {
			stop.Script(1, fmt.Sprintf("the JSON has nothing at [%d]", key))
		}
		list[key] = data
	default:
		stop.Script(1, fmt.Sprintf("a JSON value is set by name or position, not by %v", key))
	}
}

// Has tells whether Get would find something.
func (thisRef Value) Has(path ...any) bool {
	_, problem := thisRef.find(path)
	return problem == ""
}

func (thisRef Value) find(path []any) (Value, string) {
	current := thisRef.data
	for i, key := range path {
		found := false
		switch key := key.(type) {
		case string:
			var parent *object
			if parent, found = current.(*object); found {
				current, found = parent.values[key]
			}
		case int:
			var list []any
			if list, found = current.([]any); found {
				if found = key >= 0 && key < len(list); found {
					current = list[key]
				}
			}
		}
		if !found {
			return Value{}, fmt.Sprintf("the JSON has nothing at %v", path[:i+1])
		}
	}
	return Value{current}, ""
}

// String returns a text as it is, and anything else as JSON.
func (thisRef Value) String() string {
	if text, ok := thisRef.data.(string); ok {
		return text
	}
	data, err := thisRef.MarshalJSON()
	stop.IfErr(err)
	return string(data)
}

func (thisRef Value) Int() int {
	if number, ok := thisRef.data.(json.Number); ok {
		if whole, err := number.Int64(); err == nil && int64(int(whole)) == whole {
			return int(whole)
		}
	}
	return expected[int](thisRef, "a whole number")
}

func (thisRef Value) Float() float64 {
	if number, ok := thisRef.data.(json.Number); ok {
		if float, err := number.Float64(); err == nil {
			return float
		}
	}
	return expected[float64](thisRef, "a number")
}

func (thisRef Value) Bool() bool {
	if value, ok := thisRef.data.(bool); ok {
		return value
	}
	return expected[bool](thisRef, "true or false")
}

func (thisRef Value) List() []Value {
	list, ok := thisRef.data.([]any)
	if !ok {
		return expected[[]Value](thisRef, "a list")
	}
	values := make([]Value, len(list))
	for i, item := range list {
		values[i] = Value{item}
	}
	return values
}

func (thisRef Value) Map() map[string]Value {
	source, ok := thisRef.data.(*object)
	if !ok {
		return expected[map[string]Value](thisRef, "an object")
	}
	values := make(map[string]Value, len(source.values))
	for name, item := range source.values {
		values[name] = Value{item}
	}
	return values
}

func (thisRef Value) MarshalJSON() ([]byte, error) {
	var text bytes.Buffer
	err := write(&text, thisRef.data)
	return text.Bytes(), err
}

func expected[T any](value Value, kind string) (none T) {
	stop.Script(1, "the JSON value isn't "+kind+": "+value.String())
	return none
}
