// Package project finds the project directory that contains a path.
package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// ConfigFile is the path of the project configuration relative to the
// project root.
var ConfigFile = filepath.Join(".xb", "config.json")

// Project is a project directory. Only the environment name is read from its
// configuration, since the file may come from someone else.
type Project struct {
	Root        string
	Environment string
}

type configFile struct {
	Environment string `json:"environment"`
}

// Find returns the project directory containing dir, or nil if dir is not in
// a project directory.
func Find(dir string) (*Project, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for {
		path := filepath.Join(dir, ConfigFile)
		data, err := os.ReadFile(path)
		if err == nil {
			var c configFile
			if err := json.Unmarshal(data, &c); err != nil {
				return nil, fmt.Errorf("parse %s: %w", path, err)
			}
			if c.Environment == "" {
				return nil, fmt.Errorf("%s does not name an environment", path)
			}
			return &Project{Root: dir, Environment: c.Environment}, nil
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, nil
		}
		dir = parent
	}
}
