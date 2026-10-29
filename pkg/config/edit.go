package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Change sets one key of config.yaml to Value, or removes it when Value is
// nil. A nested key is dotted ("pricing.input_usd_per_m").
type Change struct {
	Key   string
	Value any
}

// Apply returns file with the changes made and every other key, its order
// and its comments kept, so the console can edit the LLM settings without
// touching the Maa paths beside them.
func Apply(file []byte, changes []Change) ([]byte, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(file)) > 0 {
		if err := yaml.Unmarshal(file, &doc); err != nil {
			return nil, err
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("config.yaml must be a mapping")
	}
	for _, ch := range changes {
		m, key := root, ch.Key
		if parent, child, nested := strings.Cut(ch.Key, "."); nested {
			sub := lookup(root, parent)
			if sub == nil {
				if ch.Value == nil {
					continue
				}
				sub = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: parent}, sub)
			}
			if sub.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("%s must be a mapping", parent)
			}
			m, key = sub, child
		}
		if err := set(m, key, ch.Value); err != nil {
			return nil, err
		}
		if m != root && len(m.Content) == 0 {
			parent, _, _ := strings.Cut(ch.Key, ".")
			set(root, parent, nil)
		}
	}
	var out bytes.Buffer
	if len(root.Content) == 0 {
		return out.Bytes(), nil
	}
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

func lookup(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func set(m *yaml.Node, key string, value any) error {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != key {
			continue
		}
		if value == nil {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return nil
		}
		var n yaml.Node
		if err := n.Encode(value); err != nil {
			return err
		}
		n.HeadComment, n.LineComment, n.FootComment = m.Content[i+1].HeadComment, m.Content[i+1].LineComment, m.Content[i+1].FootComment
		*m.Content[i+1] = n
		return nil
	}
	if value == nil {
		return nil
	}
	var n yaml.Node
	if err := n.Encode(value); err != nil {
		return err
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &n)
	return nil
}

// WriteFile replaces path atomically with mode 0600: the file may hold an
// API key.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(b)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
