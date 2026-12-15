package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// orderedObject is a JSON object that keeps its keys in the order the file has them, as Python's json does,
// so that a file setup rewrites changes only where setup changed it.
type orderedObject struct {
	keys   []string
	values map[string]any
}

func newOrderedObject() *orderedObject { return &orderedObject{values: map[string]any{}} }

func (o *orderedObject) get(key string) (any, bool) {
	value, ok := o.values[key]
	return value, ok
}

// set puts value at key, which keeps its place when it is there already, as a Python dict does.
func (o *orderedObject) set(key string, value any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func (o *orderedObject) remove(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *orderedObject) object(key string) (*orderedObject, bool) {
	value, _ := o.get(key)
	child, ok := value.(*orderedObject)
	return child, ok
}

func (o *orderedObject) str(key string) string {
	value, _ := o.get(key)
	text, _ := value.(string)
	return text
}

// parseJSON reads a JSON document, keeping each object's keys in order and numbers as written.
func parseJSON(text []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.UseNumber()
	value, err := parseValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("text after the JSON value")
	}
	return value, nil
}

func parseValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token := token.(type) {
	case json.Delim:
		switch token {
		case '{':
			o := newOrderedObject()
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				value, err := parseValue(decoder)
				if err != nil {
					return nil, err
				}
				o.set(key.(string), value)
			}
			_, err := decoder.Token()
			return o, err
		case '[':
			list := []any{}
			for decoder.More() {
				value, err := parseValue(decoder)
				if err != nil {
					return nil, err
				}
				list = append(list, value)
			}
			_, err := decoder.Token()
			return list, err
		}
		return nil, fmt.Errorf("unexpected %v", token)
	default:
		return token, nil
	}
}

// formatJSON writes value as Python's json.dumps(value, indent=2) does, so a file install.sh wrote
// comes out the same when setup has nothing to change in it.
func formatJSON(value any) []byte {
	var out bytes.Buffer
	writeJSON(&out, value, 0)
	return out.Bytes()
}

func writeJSON(out *bytes.Buffer, value any, depth int) {
	indent := func(depth int) { out.WriteString("\n" + strings.Repeat("  ", depth)) }
	switch value := value.(type) {
	case *orderedObject:
		if len(value.keys) == 0 {
			out.WriteString("{}")
			return
		}
		out.WriteString("{")
		for i, key := range value.keys {
			if i > 0 {
				out.WriteString(",")
			}
			indent(depth + 1)
			writeString(out, key)
			out.WriteString(": ")
			writeJSON(out, value.values[key], depth+1)
		}
		indent(depth)
		out.WriteString("}")
	case []any:
		if len(value) == 0 {
			out.WriteString("[]")
			return
		}
		out.WriteString("[")
		for i, item := range value {
			if i > 0 {
				out.WriteString(",")
			}
			indent(depth + 1)
			writeJSON(out, item, depth+1)
		}
		indent(depth)
		out.WriteString("]")
	case string:
		writeString(out, value)
	case json.Number:
		out.WriteString(value.String())
	case bool:
		out.WriteString(fmt.Sprint(value))
	case nil:
		out.WriteString("null")
	default:
		panic(fmt.Sprintf("no JSON for %T", value))
	}
}

// writeString quotes text as Python's json does by default, escaping every rune outside printable ASCII.
func writeString(out *bytes.Buffer, text string) {
	out.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		default:
			switch {
			case r >= 0x20 && r < 0x7f:
				out.WriteRune(r)
			case r > 0xffff:
				r -= 0x10000
				fmt.Fprintf(out, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
			default:
				fmt.Fprintf(out, `\u%04x`, r)
			}
		}
	}
	out.WriteByte('"')
}
