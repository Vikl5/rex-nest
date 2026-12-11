// Package jsonobj decodes a JSON object into its keys and values in the order
// they are written, which a Go map would lose.
package jsonobj

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Field is one key of a JSON object and its value.
type Field struct {
	Key   string
	Value json.RawMessage
}

// Decode reads a JSON object and returns its fields in file order. A key
// written twice appears twice.
func Decode(b []byte) ([]Field, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("want an object")
	}
	var out []Field
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, Field{k.(string), v})
	}
	return out, nil
}
