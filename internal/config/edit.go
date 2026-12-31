package config

import (
	"bytes"
	"errors"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"

	"leblanc.io/ravigote/internal/fsx"
	"leblanc.io/ravigote/internal/i18n"
)

// Editor changes the YAML tree in place, so that the comments written by the
// user survive.
type Editor struct {
	Config *Config
	root   *yaml.Node
}

// Edit applies change to the file under a lock. Nothing is written if change
// fails or if the result is not valid.
func Edit(paths Paths, change func(*Editor) error) error {
	path := paths.Config()
	unlock, err := fsx.Lock(paths.Lock(".config"))
	if err != nil {
		return err
	}
	defer unlock()

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(bytes.TrimSpace(data)) == 0) {
		data, err = defaultFile, nil
	}
	if err != nil {
		return err
	}
	cfg, err := parse(data)
	if err != nil {
		return i18n.E("config.invalid", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc.Kind == 0 { // only comments
		doc = yaml.Node{Kind: yaml.DocumentNode, HeadComment: string(data)}
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if err := change(&Editor{Config: cfg, root: doc.Content[0]}); err != nil {
		return err
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&doc); err != nil {
		return err
	}
	if _, err := parse(out.Bytes()); err != nil {
		return err
	}
	return fsx.WriteFile(path, out.Bytes())
}

// AddForge registers the settings of a host.
func (e *Editor) AddForge(host string, forge Forge) error {
	var value yaml.Node
	if err := value.Encode(forge); err != nil {
		return err
	}
	set(child(e.root, "forges", yaml.MappingNode), host, &value)
	if e.Config.Forges == nil {
		e.Config.Forges = map[string]Forge{}
	}
	e.Config.Forges[host] = forge
	return nil
}

// AddProject appends a project.
func (e *Editor) AddProject(p Project) error {
	if _, exists := e.Config.Project(p.Name); exists {
		return i18n.E("config.duplicate_name", p.Name)
	}
	if p.Tags == nil {
		p.Tags = []string{}
	}
	var value yaml.Node
	if err := value.Encode(p); err != nil {
		return err
	}
	list := child(e.root, "projects", yaml.SequenceNode)
	list.Content = append(list.Content, &value)
	e.Config.Projects = append(e.Config.Projects, p)
	return nil
}

// FillTest sets the test command of a project unless it already has one.
func (e *Editor) FillTest(name, command string) (bool, error) {
	list := child(e.root, "projects", yaml.SequenceNode)
	for _, node := range list.Content {
		if value := get(node, "name"); value == nil || value.Value != name {
			continue
		}
		if current := get(node, "test"); current != nil && current.Value != "" {
			return false, nil
		}
		var value yaml.Node
		if err := value.Encode(command); err != nil {
			return false, err
		}
		set(node, "test", &value)
		return true, nil
	}
	return false, i18n.E("selection.unknown", name)
}

// RemoveProject deletes a project.
func (e *Editor) RemoveProject(name string) error {
	list := child(e.root, "projects", yaml.SequenceNode)
	for i, node := range list.Content {
		if value := get(node, "name"); value != nil && value.Value == name {
			list.Content = append(list.Content[:i], list.Content[i+1:]...)
			return nil
		}
	}
	return i18n.E("selection.unknown", name)
}

func child(parent *yaml.Node, key string, kind yaml.Kind) *yaml.Node {
	node := get(parent, key)
	if node == nil {
		node = &yaml.Node{}
		set(parent, key, node)
	}
	if node.Kind != kind { // absent or null
		*node = yaml.Node{Kind: kind, HeadComment: node.HeadComment, LineComment: node.LineComment}
	}
	if len(node.Content) == 0 {
		node.Style = 0 // "[]" and "{}" become blocks
	}
	return node
}

func get(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func set(mapping *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i+1] = value
			return
		}
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, value)
}
