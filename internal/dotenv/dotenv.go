// Package dotenv reads and updates a simple KEY=VALUE file.
package dotenv

import (
	"os"
	"path/filepath"
	"strings"
)

// Load returns the file's values. Blank lines and lines starting with # are ignored.
func Load(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := parse(line); ok {
			m[k] = v
		}
	}
	return m, nil
}

func parse(line string) (k, v string, ok bool) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "#") {
		return "", "", false
	}
	k, v, ok = strings.Cut(line, "=")
	return strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`), ok
}

// Set replaces or appends one value, keeps every other line, and leaves the file
// readable only by its owner.
func Set(path, key, value string) error {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var lines []string
	if s := strings.TrimRight(string(b), "\n"); s != "" {
		lines = strings.Split(s, "\n")
	}
	entry, found := key+"="+value, false
	for i, line := range lines {
		if k, _, ok := parse(line); ok && k == key {
			lines[i], found = entry, true
		}
	}
	if !found {
		lines = append(lines, entry)
	}
	// CreateTemp makes the file with mode 0600.
	f, err := os.CreateTemp(filepath.Dir(path), ".env.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
