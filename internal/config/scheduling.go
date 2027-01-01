package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var errSchedulerEdit = errors.New("Cannot safely update scheduler.enabled. Check the configuration file and restart Redline if you changed it.")

// SaveScheduling changes only the scheduler flag. Preserve comments, unknown
// fields and secret references instead of serializing the resolved Config.
func SaveScheduling(path string, previous, enabled bool) error {
	if path == "" {
		return errSchedulerEdit
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return errSchedulerEdit
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0222 == 0 {
		return errors.New("Cannot save scheduling. Check write access to the configuration file.")
	}
	original, err := os.ReadFile(path)
	if err != nil {
		return errSchedulerEdit
	}
	updated, err := schedulerYAML(original, previous, enabled)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".redline-scheduler-*")
	if err != nil {
		return errors.New("Cannot save scheduling. Check write access to the configuration directory.")
	}
	defer os.Remove(file.Name())
	// CreateTemp makes a 0600 file; the rename must not change who can read the config.
	err = file.Chmod(info.Mode().Perm())
	if err == nil {
		_, err = file.Write(updated)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return errSchedulerEdit
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, current) {
		return errSchedulerEdit
	}
	if os.Rename(file.Name(), path) != nil {
		return errSchedulerEdit
	}
	return nil
}

func schedulerYAML(data []byte, previous, enabled bool) ([]byte, error) {
	// A byte order mark is not part of the first line: yaml.v3 does not count
	// it in columns, and nothing may be inserted before it. Edit without it.
	if body, ok := bytes.CutPrefix(data, []byte("\ufeff")); ok {
		// Only one mark is stripped when the file loads; a second is content.
		if bytes.HasPrefix(body, []byte("\ufeff")) {
			return nil, errSchedulerEdit
		}
		updated, err := schedulerYAML(body, previous, enabled)
		if err != nil {
			return nil, err
		}
		return append([]byte("\ufeff"), updated...), nil
	}
	var doc yaml.Node
	// yaml.v3 counts these line breaks but the editor splits on LF only.
	if bytes.ContainsAny(data, "\u0085\u2028\u2029") || bytes.Contains(bytes.ReplaceAll(data, []byte("\r\n"), nil), []byte("\r")) {
		return nil, errSchedulerEdit
	}
	before, _, err := decode(data)
	if err != nil || before.Scheduler.Enabled != previous || yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 {
		return nil, errSchedulerEdit
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errSchedulerEdit
	}
	lookup := func(m *yaml.Node, key string) *yaml.Node {
		for i := 0; i < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				return m.Content[i+1]
			}
		}
		return nil
	}
	lines := strings.Split(string(data), "\n")
	nl := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		nl = "\r\n"
	}
	value := strconv.FormatBool(enabled)
	section := lookup(root, "scheduler")
	if section == nil {
		i := root.Line - 1
		if i < 0 || i >= len(lines) {
			return nil, errSchedulerEdit
		}
		lines[i] = "scheduler:" + nl + "  enabled: " + value + nl + lines[i]
	} else if section.Tag == "!!null" && section.Style == 0 && section.Anchor == "" {
		// "scheduler:" with every setting commented out is a null, not a mapping.
		if section.Value != "" {
			i := section.Line - 1
			if i < 0 || i >= len(lines) {
				return nil, errSchedulerEdit
			}
			line := []rune(lines[i])
			start := section.Column - 1
			end := start + len(section.Value)
			if start < 0 || end > len(line) || string(line[start:end]) != section.Value {
				return nil, errSchedulerEdit
			}
			lines[i] = string(line[:start]) + string(line[end:])
		}
		for k := 0; k < len(root.Content); k += 2 {
			if key := root.Content[k]; key.Value == "scheduler" {
				i := key.Line - 1
				if i < 0 || i >= len(lines) {
					return nil, errSchedulerEdit
				}
				line, crlf := strings.CutSuffix(lines[i], "\r")
				lines[i] = line + nl + strings.Repeat(" ", key.Column+1) + "enabled: " + value
				if crlf {
					lines[i] += "\r"
				}
			}
		}
	} else if section.Kind != yaml.MappingNode || section.Anchor != "" {
		return nil, errSchedulerEdit
	} else if flag := lookup(section, "enabled"); flag != nil {
		if flag.Kind != yaml.ScalarNode || flag.Style != 0 || flag.Anchor != "" || flag.Tag != "!!bool" {
			return nil, errSchedulerEdit
		}
		i := flag.Line - 1
		if i < 0 || i >= len(lines) {
			return nil, errSchedulerEdit
		}
		line := []rune(lines[i])
		start := flag.Column - 1
		end := start + len(flag.Value)
		if start < 0 || end > len(line) || string(line[start:end]) != flag.Value {
			return nil, errSchedulerEdit
		}
		lines[i] = string(line[:start]) + value + string(line[end:])
	} else if section.Style&yaml.FlowStyle != 0 {
		i := section.Line - 1
		if i < 0 || i >= len(lines) {
			return nil, errSchedulerEdit
		}
		line := []rune(lines[i])
		start := section.Column - 1
		if start < 0 || start >= len(line) || line[start] != '{' {
			return nil, errSchedulerEdit
		}
		lines[i] = string(line[:start+1]) + "enabled: " + value + ", " + string(line[start+1:])
	} else {
		i := section.Line - 1
		if i < 0 || i >= len(lines) {
			return nil, errSchedulerEdit
		}
		lines[i] = strings.Repeat(" ", section.Column-1) + "enabled: " + value + nl + lines[i]
	}
	updated := []byte(strings.Join(lines, "\n"))
	after, _, err := decode(updated)
	before.Scheduler.Enabled = enabled
	if err != nil || !reflect.DeepEqual(before, after) {
		return nil, errSchedulerEdit
	}
	return updated, nil
}
