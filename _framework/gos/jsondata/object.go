package jsondata

import (
	"bytes"
	"encoding/json"
)

// object is a JSON object that keeps its names in the order they were written.
type object struct {
	names  []string
	values map[string]any
}

func (thisRef *object) set(name string, value any) {
	if _, known := thisRef.values[name]; !known {
		thisRef.names = append(thisRef.names, name)
	}
	thisRef.values[name] = value
}

// parse reads JSON into *object, []any, string, json.Number, bool and nil.
func parse(data []byte) (any, error) {
	var valid json.RawMessage // checks all of it, and that nothing follows
	if err := json.Unmarshal(data, &valid); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber() // keeps numbers as they were written
	return parseNext(decoder)
}

func parseNext(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}

	switch token {
	case json.Delim('{'):
		result := &object{values: map[string]any{}}
		for decoder.More() {
			name, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := parseNext(decoder)
			if err != nil {
				return nil, err
			}
			result.set(name.(string), value)
		}
		_, err = decoder.Token() // the closing }
		return result, err
	case json.Delim('['):
		result := []any{}
		for decoder.More() {
			value, err := parseNext(decoder)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
		}
		_, err = decoder.Token() // the closing ]
		return result, err
	}
	return token, nil
}

// write adds what parse returned to text, as compact JSON.
func write(text *bytes.Buffer, data any) error {
	switch data := data.(type) {
	case *object:
		text.WriteByte('{')
		for i, name := range data.names {
			if i > 0 {
				text.WriteByte(',')
			}
			if err := write(text, name); err != nil {
				return err
			}
			text.WriteByte(':')
			if err := write(text, data.values[name]); err != nil {
				return err
			}
		}
		text.WriteByte('}')
		return nil
	case []any:
		text.WriteByte('[')
		for i, item := range data {
			if i > 0 {
				text.WriteByte(',')
			}
			if err := write(text, item); err != nil {
				return err
			}
		}
		text.WriteByte(']')
		return nil
	}
	plain, err := encode(data, "")
	text.Write(plain)
	return err
}

// encode is json.Marshal, but leaves <, > and & readable.
func encode(value any, indent string) ([]byte, error) {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", indent)
	err := encoder.Encode(value)
	return bytes.TrimSuffix(text.Bytes(), []byte("\n")), err
}
