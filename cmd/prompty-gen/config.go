package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/token"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	extYAML    = ".yaml"
	extYML     = ".yml"
	extJSON    = ".json"
	modeConsts = "consts"
	modeTypes  = "types"
)

// Config is the prompty-gen configuration (prompty.yaml).
type Config struct {
	Version  string    `yaml:"version"`
	Packages []Package `yaml:"packages"`
}

// Package defines one output package with its manifest sources and options.
// Strict break: max_retries/enable_validation removed; unknown fields fail via KnownFields.
type Package struct {
	Name         string              `yaml:"name"`    // e.g. "prompts"
	Path         string              `yaml:"path"`    // output directory for generated code
	Queries      []string            `yaml:"queries"` // paths or globs for manifest files
	PackageName  string              `yaml:"package"` // Go package name (default: name)
	SourceBundle *SourceBundleConfig `yaml:"source_bundle"`
	Mode         string              `yaml:"mode"` // "consts" | "types" (default: "types")
}

// SourceBundleConfig supplies the runtime source binding for a types package.
// Root is relative to the config directory; partial names are relative to Root.
type SourceBundleConfig struct {
	Root       string            `yaml:"root"`
	Partials   string            `yaml:"partials"`
	Resolution map[string]string `yaml:"resolution"`
}

func (s *SourceBundleConfig) validate() error {
	if strings.TrimSpace(s.Root) == "" {
		return errors.New("source_bundle root is required")
	}
	if s.Partials != "" {
		if slices.Contains(strings.Split(s.Partials, "/"), "..") {
			return errors.New("source_bundle partials must not traverse parents")
		}
		if strings.HasPrefix(s.Partials, "/") || strings.Contains(s.Partials, `\`) {
			return errors.New("source_bundle partials must be root-relative slash paths")
		}
		if _, err := path.Match(s.Partials, ""); err != nil {
			return fmt.Errorf("source_bundle partials: %w", err)
		}
	}
	return nil
}

// IsConsts returns true when mode is "consts".
func (p *Package) IsConsts() bool {
	return strings.ToLower(p.Mode) == modeConsts
}

// IsTypes returns true when mode is "types" or empty (default).
func (p *Package) IsTypes() bool {
	m := strings.ToLower(p.Mode)
	return m == "" || m == modeTypes
}

// LoadConfig reads and parses prompty.yaml from path.
// Uses KnownFields(true) so legacy fields (max_retries, enable_validation) cause hard-fail.
//
//nolint:gocognit // Validate the complete configuration document and each package before generation.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("config must contain exactly one YAML document")
	}
	if c.Version == "" {
		c.Version = "1"
	}
	if c.Version != "1" {
		return nil, fmt.Errorf("unsupported config version %q (use 1)", c.Version)
	}
	if len(c.Packages) == 0 {
		return nil, errors.New("config packages must not be empty")
	}
	for i := range c.Packages {
		p := &c.Packages[i]
		if p.PackageName == "" {
			p.PackageName = p.Name
		}
		if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Path) == "" || len(p.Queries) == 0 {
			return nil, fmt.Errorf("package %q requires name, path and queries", p.Name)
		}
		if !token.IsIdentifier(p.PackageName) || p.PackageName == "_" {
			return nil, fmt.Errorf("package %q: invalid Go package name %q", p.Name, p.PackageName)
		}
		for _, query := range p.Queries {
			if strings.TrimSpace(query) == "" {
				return nil, fmt.Errorf("package %q: empty source query", p.Name)
			}
		}
		if p.Mode == "" {
			p.Mode = modeTypes
		}
		m := strings.ToLower(p.Mode)
		if p.SourceBundle != nil {
			if m != modeTypes {
				return nil, fmt.Errorf("package %q: source_bundle requires types mode", p.Name)
			}
			if err := p.SourceBundle.validate(); err != nil {
				return nil, fmt.Errorf("package %q: %w", p.Name, err)
			}
		}
		if m != modeConsts && m != modeTypes {
			return nil, fmt.Errorf("package %q: invalid mode %q (use consts or types)", p.Name, p.Mode)
		}
	}
	return &c, nil
}

// ResolveSources expands globs (queries) into manifest file paths relative to configDir.
// If a path is a directory (ends with / or exists as dir), it recursively finds all *.yaml, *.yml, *.json (case-insensitive).
func (p *Package) ResolveSources(configDir string) ([]string, error) {
	var out []string
	seen := make(map[string]bool)
	for _, glob := range p.Queries {
		base := filepath.Join(configDir, glob)
		info, err := os.Stat(base)
		isDir := err == nil && info != nil && info.IsDir()
		trimmed := strings.TrimSuffix(glob, "/")
		isDirPath := trimmed != glob || isDir
		if isDirPath || isDir {
			walkErr := filepath.WalkDir(base, func(path string, d os.DirEntry, walkEntryErr error) error {
				return collectSourceEntry(path, d, walkEntryErr, seen, &out)
			})
			if walkErr != nil {
				return nil, fmt.Errorf("walk %q: %w", base, walkErr)
			}
			continue
		}
		if err := appendGlobSources(base, seen, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func collectSourceEntry(path string, d os.DirEntry, walkEntryErr error, seen map[string]bool, out *[]string) error {
	if walkEntryErr != nil {
		return walkEntryErr
	}
	if d.IsDir() {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != extYAML && ext != extYML && ext != extJSON {
		return nil
	}
	if !seen[path] {
		seen[path] = true
		*out = append(*out, path)
	}
	return nil
}

func appendGlobSources(base string, seen map[string]bool, out *[]string) error {
	matches, err := filepath.Glob(base)
	if err != nil {
		return fmt.Errorf("glob %q: %w", base, err)
	}
	for _, m := range matches {
		info, err := os.Stat(m)
		if err != nil || info.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(m))
		if ext != extYAML && ext != extYML && ext != extJSON {
			continue
		}
		if !seen[m] {
			seen[m] = true
			*out = append(*out, m)
		}
	}
	return nil
}
