// Package recovery implements offline data inventory and export for cmcc-notify.
package recovery

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"

	"github.com/thekfjie/cmcc-notify/server/internal/config"
)

const format = "cmcc-notify-recovery"

type member struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type manifest struct {
	Format   string   `json:"format"`
	Version  int      `json:"version"`
	EnvNames []string `json:"environment_variables"`
	Files    []member `json:"files"`
}

// Run implements the data CLI without starting any network clients or handlers.
func Run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: data describe|check|export|verify [flags]")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "config.yaml", "instance configuration")
	environment := flags.String("environment-file", "", "service environment file")
	unit := flags.String("unit", "", "systemd service definition")
	target := flags.String("output", "", "absolute recovery directory")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected recovery argument")
	}
	encode := json.NewEncoder(stdout)
	encode.SetIndent("", "  ")
	if args[0] == "verify" {
		m, err := verify(*target)
		if err != nil {
			return err
		}
		return encode.Encode(map[string]any{"verified": true, "format": m.Format, "files": len(m.Files)})
	}
	if args[0] != "describe" && args[0] != "check" && args[0] != "export" {
		return errors.New("unknown data operation")
	}
	layout, err := config.DiscoverRecovery(*configPath)
	if err != nil {
		return err
	}
	m, err := plan(layout, *environment, *unit)
	if err != nil {
		return err
	}
	if args[0] == "describe" {
		return encode.Encode(m)
	}
	if len(m.EnvNames) != 0 && *environment == "" {
		return errors.New("configuration references environment variables; provide -environment-file")
	}
	if _, err = config.Load(*configPath); err != nil {
		return errors.New("instance configuration or its linked state did not pass the service loader")
	}
	checkLayout := func() error {
		current, err := config.DiscoverRecovery(*configPath)
		if err != nil || !reflect.DeepEqual(layout, current) {
			return errors.New("instance recovery inputs changed; retry")
		}
		return nil
	}
	if args[0] == "export" {
		if err := export(*target, &m, checkLayout); err != nil {
			return err
		}
	} else if err := populate("", &m); err != nil {
		return err
	} else if err := checkLayout(); err != nil {
		return err
	}
	return encode.Encode(m)
}

func plan(layout config.RecoveryLayout, environment, unit string) (manifest, error) {
	sources := map[string]string{"config/config.yaml": layout.Config}
	if layout.State != "" {
		sources["data/state.yaml"] = layout.State
	}
	for index, source := range layout.Secrets {
		sources[fmt.Sprintf("secrets/%03d", index+1)] = source
	}
	if environment != "" {
		sources["deploy/service.env"] = environment
	}
	if unit != "" {
		sources["deploy/cmcc-notify.service"] = unit
	}
	paths := make([]string, 0, len(sources))
	for path := range sources {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	m := manifest{Format: format, Version: 1, EnvNames: layout.EnvNames, Files: make([]member, 0, len(paths))}
	for _, path := range paths {
		source, err := filepath.Abs(sources[path])
		if err != nil {
			return manifest{}, err
		}
		m.Files = append(m.Files, member{Path: path, Source: source})
	}
	return m, nil
}

func regularFile(path string, private bool) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || private && runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("recovery file is not a regular file with the required permissions")
	}
	return os.ReadFile(path)
}

func fingerprint(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func populate(target string, m *manifest) error {
	for index := range m.Files {
		file := &m.Files[index]
		data, err := regularFile(file.Source, false)
		if err != nil {
			return fmt.Errorf("%s: %w", file.Path, err)
		}
		if target != "" {
			path := filepath.Join(target, filepath.FromSlash(file.Path))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				return err
			}
		}
		file.Bytes, file.SHA256 = len(data), fingerprint(data)
	}
	return nil
}

func export(target string, m *manifest, checkLayout func() error) (err error) {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target {
		return errors.New("use an absolute path inside a private parent")
	}
	parent := filepath.Dir(target)
	actual, err := filepath.EvalSymlinks(parent)
	if err != nil || actual != parent {
		return errors.New("recovery parent must be a real directory")
	}
	info, err := os.Stat(parent)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return errors.New("recovery parent must be private")
	}
	if err := os.Mkdir(target, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(target)
		}
	}()
	if err := populate(target, m); err != nil {
		return err
	}
	for _, file := range m.Files {
		data, err := regularFile(file.Source, false)
		if err != nil || fingerprint(data) != file.SHA256 {
			return errors.New("instance data changed during export; retry")
		}
	}
	if err := checkLayout(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(target, "manifest.json"), append(data, '\n'), 0600)
}

func verify(target string) (manifest, error) {
	if !filepath.IsAbs(target) {
		return manifest{}, errors.New("use an absolute recovery path")
	}
	root, err := filepath.EvalSymlinks(target)
	if err != nil || root != target {
		return manifest{}, errors.New("recovery path must be a real directory")
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return manifest{}, errors.New("recovery directory must be private")
	}
	data, err := checkedMember(target, "manifest.json")
	if err != nil {
		return manifest{}, err
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil || m.Format != format || m.Version != 1 {
		return manifest{}, errors.New("unsupported recovery manifest")
	}
	seen := map[string]bool{}
	for _, file := range m.Files {
		if seen[file.Path] || file.Path == "manifest.json" {
			return manifest{}, errors.New("duplicate or invalid recovery member")
		}
		seen[file.Path] = true
		content, err := checkedMember(target, file.Path)
		if err != nil || len(content) != file.Bytes || fingerprint(content) != file.SHA256 {
			return manifest{}, errors.New("recovery member failed verification")
		}
	}
	if !seen["config/config.yaml"] {
		return manifest{}, errors.New("instance configuration is missing")
	}
	return m, nil
}

func checkedMember(target, name string) ([]byte, error) {
	if !filepath.IsLocal(name) || filepath.ToSlash(filepath.Clean(name)) != name {
		return nil, errors.New("invalid recovery member path")
	}
	path := filepath.Join(target, filepath.FromSlash(name))
	actual, err := filepath.EvalSymlinks(path)
	if err != nil || actual != path {
		return nil, errors.New("recovery member is missing or is a symbolic link")
	}
	return regularFile(path, true)
}
