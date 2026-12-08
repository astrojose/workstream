package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
	"github.com/astrojose/workstream/internal/apperr"
)

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func Name(kind, value string) error {
	if !namePattern.MatchString(value) || strings.Contains(value, "..") {
		return apperr.New(apperr.Invalid, "invalid %s %q", kind, value)
	}
	return nil
}

func Component(kind, value string) error {
	if strings.TrimSpace(value) == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\\x00") {
		return apperr.New(apperr.Invalid, "invalid %s %q", kind, value)
	}
	return nil
}

func Absolute(path, relativeTo string) (string, error) {
	if path == "" {
		return "", apperr.New(apperr.Invalid, "path cannot be empty")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(relativeTo, path)
	}
	return filepath.Abs(path)
}

func ReadTOML(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	meta, err := toml.Decode(string(data), value)
	if err != nil {
		return apperr.New(apperr.Invalid, "%s: %v", path, err)
	}
	if keys := meta.Undecoded(); len(keys) != 0 {
		return apperr.New(apperr.Invalid, "%s: unknown field %s", path, keys[0])
	}
	return nil
}

// Replace publishes a complete file with a rename on the same filesystem.
func Replace(path string, data []byte) error {
	return write(path, func(file *os.File) error {
		_, err := file.Write(data)
		return err
	})
}

func WriteTOML(path string, value any) error {
	return write(path, func(file *os.File) error {
		return toml.NewEncoder(file).Encode(value)
	})
}

func write(path string, encode func(*os.File) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".workstream-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(encode(file), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// Lock serializes processes using the same state. The file stays in place so
// waiters always lock the same inode, and the OS releases locks on process exit.
func Lock(path string) (func(), error) {
	return lock(path, syscall.LOCK_EX)
}

// ReadLock allows concurrent readers while excluding writers.
func ReadLock(path string) (func(), error) {
	return lock(path, syscall.LOCK_SH)
}

func lock(path string, mode int) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), mode)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { file.Close() }, nil
}
