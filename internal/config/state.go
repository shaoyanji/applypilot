package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// State is a JSON object file with independent named sections, so seed and
// ingest can share one state file without clobbering each other.
type State struct {
	path string
	data map[string]json.RawMessage
}

// LoadState reads path. A missing file yields an empty state.
func LoadState(path string) (*State, error) {
	s := &State{path: path, data: map[string]json.RawMessage{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("state %s: %w", path, err)
	}
	return s, nil
}

// Get decodes a section into v. It reports whether the section existed.
func (s *State) Get(section string, v any) (bool, error) {
	raw, ok := s.data[section]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, v)
}

// Set replaces a section.
func (s *State) Set(section string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.data[section] = b
	return nil
}

// Save writes the state atomically.
func (s *State) Save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.data, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
