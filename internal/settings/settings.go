// Package settings writes the Setup view's choices to config.json and the env file.
package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Change is what to write. Set and Unset change top-level keys of config.json
// and leave every other key as it was. Env sets lines in the env file, in
// order; an empty value removes the line.
type Change struct {
	Set   [][2]any // key, value
	Unset []string
	Env   [][2]string
}

// Paths are the files Save writes.
type Paths struct {
	Dir, Config, Env string
}

const envHeader = "# rex-nest secrets, written by the setup screen. Only you can read this file."

// Save writes the change. The env file is readable by you only.
func Save(p Paths, c Change) error {
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return err
	}
	config := readObject(p.Config)
	for _, k := range c.Unset {
		config = slices.DeleteFunc(config, func(kv field) bool { return kv.key == k })
	}
	for _, kv := range c.Set {
		k := kv[0].(string)
		raw, err := marshal(kv[1])
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(config, func(f field) bool { return f.key == k }); i >= 0 {
			config[i].value = raw
		} else {
			config = append(config, field{k, raw})
		}
	}
	if err := writeAtomic(p.Config, formatObject(config), 0); err != nil {
		return err
	}

	if len(c.Env) == 0 {
		return nil
	}
	var lines []string
	if b, err := os.ReadFile(p.Env); err == nil {
		lines = strings.Split(string(b), "\n")
		if lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	} else {
		lines = []string{envHeader}
	}
	for _, kv := range c.Env {
		k, v := kv[0], kv[1]
		i := slices.IndexFunc(lines, func(l string) bool { return keyOf(l) == k })
		switch {
		case v == "" && i >= 0:
			lines = slices.Delete(lines, i, i+1)
		case v == "":
		case i >= 0:
			lines[i] = "export " + k + "=" + Quote(v)
		default:
			lines = append(lines, "export "+k+"="+Quote(v))
		}
	}
	return writeAtomic(p.Env, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// Quote puts v in single quotes for a shell.
func Quote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

var keyRE = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_]\w*)=`)

func keyOf(line string) string {
	if m := keyRE.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	perm := mode
	if perm == 0 {
		perm = 0o644
	}
	if err := os.WriteFile(tmp, b, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	if mode != 0 {
		return os.Chmod(path, mode)
	}
	return nil
}

// field is one key of a JSON object, in file order.
type field struct {
	key   string
	value json.RawMessage
}

// readObject reads a JSON object and keeps its key order. A missing or
// broken file reads as an empty object.
func readObject(path string) []field {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseObject(b)
}

// parseObject decodes a JSON object and keeps its key order; anything else
// decodes as an empty object.
func parseObject(b []byte) []field {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var out []field
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil
		}
		key := k.(string)
		if i := slices.IndexFunc(out, func(f field) bool { return f.key == key }); i >= 0 {
			out[i].value = v // a repeated key: the last one wins, as in JSON.parse
		} else {
			out = append(out, field{key, v})
		}
	}
	return out
}

func marshal(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// formatObject writes fields as a JSON object indented by two spaces.
func formatObject(fields []field) []byte {
	if len(fields) == 0 {
		return []byte("{}\n")
	}
	var b bytes.Buffer
	b.WriteString("{\n")
	for i, f := range fields {
		k, _ := marshal(f.key)
		b.WriteString("  ")
		b.Write(k)
		b.WriteString(": ")
		var v bytes.Buffer
		if json.Indent(&v, f.value, "  ", "  ") != nil {
			v.Write(f.value)
		}
		b.Write(v.Bytes())
		if i < len(fields)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return b.Bytes()
}

// Paths for a config folder.
func PathsIn(dir string) Paths {
	return Paths{Dir: dir, Config: filepath.Join(dir, "config.json"), Env: filepath.Join(dir, "env")}
}

// Merge lays the values over the JSON object base, keeping base's key order
// and adding new keys at the end, then drops every empty string. A base that
// isn't an object counts as empty.
func Merge(base json.RawMessage, values [][2]string) json.RawMessage {
	var fields []field
	if len(base) > 0 {
		fields = parseObject(base)
	}
	for _, kv := range values {
		raw, _ := marshal(kv[1])
		if i := slices.IndexFunc(fields, func(f field) bool { return f.key == kv[0] }); i >= 0 {
			fields[i].value = raw
		} else {
			fields = append(fields, field{kv[0], raw})
		}
	}
	fields = slices.DeleteFunc(fields, func(f field) bool { return string(f.value) == `""` })
	var b bytes.Buffer
	b.WriteString("{")
	for i, f := range fields {
		if i > 0 {
			b.WriteString(",")
		}
		k, _ := marshal(f.key)
		b.Write(k)
		b.WriteString(":")
		b.Write(f.value)
	}
	b.WriteString("}")
	return b.Bytes()
}
