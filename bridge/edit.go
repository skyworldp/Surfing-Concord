package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Parse for structure, but splice only the requested values into the original bytes.
// A full yaml.Marshal round trip would reorder anchors, reformat comments and break Tile's markers.
type document struct {
	raw    []byte
	root   *yaml.Node
	starts []int
}

func parse(raw []byte) (*document, error) {
	if len(raw) > 16<<20 || !utf8.Valid(raw) {
		return nil, errors.New("config.yaml must be UTF-8 and at most 16 MiB")
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var node, other yaml.Node
	if err := dec.Decode(&node); err != nil {
		return nil, fmt.Errorf("YAML: %w", err)
	}
	if len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode || dec.Decode(&other) != io.EOF {
		return nil, errors.New("expected a single YAML mapping")
	}
	d := &document{raw: raw, root: node.Content[0], starts: []int{0}}
	if bytes.HasPrefix(raw, []byte("\xEF\xBB\xBF")) {
		d.starts[0] = 3
	}
	for i, b := range raw {
		if b == '\n' {
			d.starts = append(d.starts, i+1)
		}
	}
	if err := unique(d.root, 0); err != nil {
		return nil, err
	}
	return d, nil
}

func unique(n *yaml.Node, depth int) error {
	if depth > 128 {
		return errors.New("YAML nesting is too deep")
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if seen[k.Value] {
				return fmt.Errorf("duplicate YAML key at line %d", k.Line)
			}
			seen[k.Value] = true
		}
	}
	for _, c := range n.Content {
		if err := unique(c, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func field(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
func (d *document) get(path ...string) *yaml.Node {
	n := d.root
	for _, k := range path {
		n = field(n, k)
	}
	return n
}

func (d *document) offset(n *yaml.Node) int {
	if n.Line < 1 || n.Line > len(d.starts) {
		return len(d.raw)
	}
	pos := d.starts[n.Line-1]
	for j := 1; j < n.Column && pos < len(d.raw); j++ {
		_, size := utf8.DecodeRune(d.raw[pos:])
		pos += size
	}
	return pos
}

// Quoted strings, JSON-style flow collections and plain tokens have different delimiters.
func tokenEnd(raw []byte, at int, flow bool) (int, error) {
	if at >= len(raw) {
		return at, nil
	}
	depth := 0
	var quote byte
	for i := at; i < len(raw); i++ {
		b := raw[i]
		if quote != 0 {
			if b == '\\' && quote == '"' {
				i++
				continue
			}
			if b == quote {
				if b == '\'' && i+1 < len(raw) && raw[i+1] == '\'' {
					i++
					continue
				}
				quote = 0
				if depth == 0 {
					return i + 1, nil
				}
			}
			continue
		}
		if b == '#' && (i == at || bytes.ContainsAny(raw[i-1:i], " \t\r\n")) {
			if depth == 0 {
				return trimEnd(raw, at, i), nil
			}
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			continue
		}
		if (i == at || depth > 0) && (b == '\'' || b == '"') {
			quote = b
			continue
		}
		if (i == at || depth > 0) && (b == '[' || b == '{') {
			depth++
			continue
		}
		if depth > 0 && (b == ']' || b == '}') {
			depth--
			if depth == 0 {
				return i + 1, nil
			}
			continue
		}
		if depth == 0 && (b == '\n' || b == '\r' || (flow && (b == ',' || b == ']' || b == '}'))) {
			return trimEnd(raw, at, i), nil
		}
	}
	if depth != 0 || quote != 0 {
		return 0, errors.New("cannot edit this YAML token safely")
	}
	return trimEnd(raw, at, len(raw)), nil
}

func trimEnd(raw []byte, start, end int) int {
	for end > start && (raw[end-1] == ' ' || raw[end-1] == '\t') {
		end--
	}
	return end
}

func (d *document) splice(start, end int, v string) error {
	if start < 0 || end < start || end > len(d.raw) {
		return errors.New("invalid YAML span")
	}
	raw := make([]byte, 0, len(d.raw)+len(v))
	raw = append(raw, d.raw[:start]...)
	raw = append(raw, v...)
	raw = append(raw, d.raw[end:]...)
	next, err := parse(raw)
	if err != nil {
		return err
	}
	*d = *next
	return nil
}

func isNull(n *yaml.Node) bool { return n == nil || n.ShortTag() == "!!null" }

func (d *document) set(value any, path ...string) error {
	if len(path) == 0 {
		return errors.New("empty YAML path")
	}
	old := d.get(path...)
	var prior any
	if old != nil && old.Decode(&prior) == nil {
		a, e := json.Marshal(prior)
		b, f := json.Marshal(value)
		if e == nil && f == nil && bytes.Equal(a, b) {
			return nil
		}
	}
	m := d.root
	for i, k := range path {
		if m.Kind != yaml.MappingNode || m.Anchor != "" || (i > 0 && field(m, "<<") != nil) {
			return fmt.Errorf("cannot edit alias, merge or non-map at %s", strings.Join(path[:i], "."))
		}
		n := field(m, k)
		if i < len(path)-1 && !isNull(n) {
			m = n
			continue
		}
		val := value
		for j := len(path) - 1; j > i; j-- {
			val = map[string]any{path[j]: val}
		}
		encoded, err := json.Marshal(val)
		if err != nil {
			return err
		}
		token := string(encoded)
		flow := m.Style&yaml.FlowStyle != 0
		if n == nil {
			if flow {
				end, err := tokenEnd(d.raw, d.offset(m), true)
				if err != nil || end == 0 || d.raw[end-1] != '}' {
					return errors.New("unsafe YAML insertion")
				}
				sep := ""
				if len(m.Content) > 0 && !strings.HasSuffix(strings.TrimSpace(string(d.raw[:end-1])), ",") {
					sep = ", "
				}
				if err = d.splice(end-1, end-1, sep+k+": "+token); err != nil {
					return err
				}
			} else {
				if len(m.Content) == 0 {
					return errors.New("empty block map")
				}
				first := m.Content[0]
				start := d.starts[first.Line-1]
				indent := strings.Repeat(" ", first.Column-1)
				eol := "\n"
				if bytes.Contains(d.raw, []byte("\r\n")) {
					eol = "\r\n"
				}
				if err = d.splice(start, start, indent+k+": "+token+eol); err != nil {
					return err
				}
			}
		} else {
			if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Kind == yaml.MappingNode ||
				n.Style&(yaml.LiteralStyle|yaml.FoldedStyle|yaml.TaggedStyle) != 0 {
				return fmt.Errorf("cannot safely modify anchored or multiline %s", k)
			}
			start := d.offset(n)
			end := start
			if isNull(n) && n.Value == "" {
				token = " " + token
			} else if n.Kind == yaml.SequenceNode && n.Style&yaml.FlowStyle == 0 {
				if len(n.Content) == 0 {
					return errors.New("invalid port sequence")
				}
				for _, item := range n.Content {
					if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!int" {
						return errors.New("port list must contain integers")
					}
				}
				last := n.Content[len(n.Content)-1]
				end, err = tokenEnd(d.raw, d.offset(last), false)
				if err != nil {
					return err
				}
				// Preserve comments between block list items.
				eol := "\n"
				if bytes.Contains(d.raw, []byte("\r\n")) {
					eol = "\r\n"
				}
				for _, line := range strings.Split(string(d.raw[start:end]), "\n") {
					if j := strings.IndexByte(line, '#'); j >= 0 {
						token += eol + strings.Repeat(" ", n.Column-1) + strings.TrimSuffix(line[j:], "\r")
					}
				}
			} else {
				end, err = tokenEnd(d.raw, start, flow)
				if err != nil {
					return err
				}
				if n.Style == 0 && n.Kind == yaml.ScalarNode && string(d.raw[start:end]) != n.Value {
					return fmt.Errorf("cannot safely modify multiline %s", k)
				}
			}
			if err = d.splice(start, end, token); err != nil {
				return err
			}
		}
		var after any
		changed := d.get(path...)
		if changed == nil || changed.Decode(&after) != nil {
			return errors.New("YAML change could not be verified")
		}
		a, _ := json.Marshal(after)
		b, _ := json.Marshal(value)
		if !bytes.Equal(a, b) {
			return errors.New("YAML value verification failed")
		}
		return nil
	}
	return errors.New("missing YAML target")
}
